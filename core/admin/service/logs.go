package service

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/go-zoox/ingress/core/admin/config"
)

// LogKind selects access or error log file.
type LogKind string

const (
	LogAccess LogKind = "access"
	LogError  LogKind = "error"
)

// LogQuery filters log lines.
type LogQuery struct {
	Kind     LogKind
	Q        string
	Host     string
	Path     string // access only: prefix match on request path
	Status   string // access only: "", "2", "3", "4", "5"
	CacheHit string // access only: "", "0", "1"
	WAFBlock string // access only: "", "0", "1"
	Limit    int
	Offset   int64 // byte offset for incremental tail; 0 = snapshot tail
}

// LogResult is the logs API payload.
type LogResult struct {
	Lines  []string `json:"lines"`
	Count  int      `json:"count"`
	Offset int64    `json:"offset"`
}

// Logs reads configured access and error log files.
type Logs struct {
	accessPath string
	errorPath  string
}

func NewLogs(cfg *config.Config) *Logs {
	return &Logs{
		accessPath: strings.TrimSpace(cfg.AccessLogPath),
		errorPath:  strings.TrimSpace(cfg.ErrorLogPath),
	}
}

func (l *Logs) AccessLogPath() string {
	if l == nil {
		return ""
	}
	return l.accessPath
}

func (l *Logs) ErrorLogPath() string {
	if l == nil {
		return ""
	}
	return l.errorPath
}

func (l *Logs) logPath(kind LogKind) string {
	if kind == LogError {
		return l.errorPath
	}
	return l.accessPath
}

func (l *Logs) Search(q LogQuery) (LogResult, error) {
	if q.Kind == "" {
		q.Kind = LogAccess
	}
	path := l.logPath(q.Kind)
	if path == "" {
		return LogResult{}, nil
	}
	if q.Offset > 0 {
		return tailSinceOffset(path, q)
	}
	lines, err := tailLogFile(path, q.Limit)
	if err != nil {
		return LogResult{}, err
	}
	out := filterLines(lines, q)
	size, _ := fileSize(path)
	return LogResult{Lines: normalizeLogLines(out), Count: len(out), Offset: size}, nil
}

func (l *Logs) TailAccess(max int) ([]string, error) {
	path := strings.TrimSpace(l.accessPath)
	if path == "" {
		return nil, nil
	}
	return tailLogFile(path, max)
}

// TailIngressAccess returns up to maxLines ingress access log lines, skipping
// zoox/admin framework noise that may share the same file. It scans backwards
// from the end of the file within a bounded byte budget, so noise does not make
// it load the whole log into memory.
func (l *Logs) TailIngressAccess(maxLines int) ([]string, error) {
	path := strings.TrimSpace(l.accessPath)
	if path == "" {
		return nil, nil
	}
	if maxLines <= 0 {
		maxLines = 8000
	}
	return tailFilteredLines(path, maxLines, maxLogTailScanBytes, func(line string) bool {
		_, ok := parseAccessLine(line)
		return ok
	})
}

const (
	// maxLogScanLines is the line budget used by metrics window sizing.
	maxLogScanLines = 500000

	// maxLogTailLines caps how many lines one snapshot tail query may return.
	maxLogTailLines = 50000

	// maxLogTailScanBytes caps how many bytes are read from the end of a log
	// file by any tail query (snapshot, filtered tail, context, distinct hosts).
	// Admin log endpoints previously scanned the entire file into a []string,
	// which OOM-killed the ingress container once access.log reached several GB.
	maxLogTailScanBytes = 16 << 20 // 16 MiB

	// maxLogIncrementalBytes caps one offset-based incremental read. The caller
	// receives the offset after the last complete line and catches up on the
	// next poll instead of reading an unbounded amount in one request.
	maxLogIncrementalBytes = 2 << 20 // 2 MiB

	// maxLogReadConcurrency bounds how many log scans run at the same time so
	// parallel admin tabs cannot multiply the per-request memory budget.
	maxLogReadConcurrency = 4
)

var logReadSlots = make(chan struct{}, maxLogReadConcurrency)

// acquireLogReadSlot blocks until a log scan slot is free and returns the
// release function. Callers must invoke it once.
func acquireLogReadSlot() func() {
	logReadSlots <- struct{}{}
	return func() { <-logReadSlots }
}

// tailFilteredLines returns up to limit trailing lines accepted by keep
// (nil keeps every line). It grows a read window from the end of the file until
// enough lines are collected or the start of the file / maxScanBytes is
// reached, so it never loads a whole multi-GB log into memory.
func tailFilteredLines(path string, limit, maxScanBytes int, keep func(string) bool) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > maxLogTailLines {
		limit = maxLogTailLines
	}
	if maxScanBytes <= 0 {
		maxScanBytes = maxLogTailScanBytes
	}

	release := acquireLogReadSlot()
	defer release()

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open log %s: %w", path, err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	if size <= 0 {
		return nil, nil
	}

	window := int64(64 << 10)
	if window > size {
		window = size
	}
	for {
		if window > size {
			window = size
		}
		if window > int64(maxScanBytes) {
			window = int64(maxScanBytes)
		}
		start := size - window
		buf := make([]byte, window)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return nil, err
		}
		lines := splitTailWindow(buf, start > 0)
		if keep != nil && len(lines) > 0 {
			filtered := make([]string, 0, len(lines))
			for _, line := range lines {
				if keep(line) {
					filtered = append(filtered, line)
				}
			}
			lines = filtered
		}
		if len(lines) >= limit || start == 0 || window >= int64(maxScanBytes) {
			if len(lines) > limit {
				lines = lines[len(lines)-limit:]
			}
			return lines, nil
		}
		window *= 4
	}
}

// splitTailWindow splits a raw tail window into lines. When the window starts
// mid-file (start > 0), the first element is a partial line and is dropped.
func splitTailWindow(buf []byte, dropPartialFirst bool) []string {
	if len(buf) == 0 {
		return nil
	}
	raw := strings.Split(string(buf), "\n")
	if len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	if dropPartialFirst && len(raw) > 0 {
		raw = raw[1:]
	}
	return raw
}

func filterIngressAccessLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if looksLikeAccessLogLine(line) {
			out = append(out, line)
		}
	}
	return out
}

// tailSinceOffset reads new bytes after q.Offset in bounded chunks. It returns
// the offset after the last complete line it consumed so the caller can catch
// up on the next poll without ever loading the rest of the file at once.
func tailSinceOffset(path string, q LogQuery) (LogResult, error) {
	return tailSinceOffsetWithBudget(path, q, maxLogIncrementalBytes)
}

func tailSinceOffsetWithBudget(path string, q LogQuery, maxBytes int) (LogResult, error) {
	if maxBytes <= 0 {
		maxBytes = maxLogIncrementalBytes
	}
	release := acquireLogReadSlot()
	defer release()

	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return LogResult{}, nil
		}
		return LogResult{}, err
	}
	size := fi.Size()
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > size {
		// The log was truncated or rotated while the caller held a stale offset.
		offset = 0
	}
	if offset >= size {
		return LogResult{Offset: size}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return LogResult{}, nil
		}
		return LogResult{}, fmt.Errorf("open log %s: %w", path, err)
	}
	defer f.Close()

	// If the offset points into the middle of a line (for example the writer was
	// between writes), skip the rest of that fragment so callers never receive a
	// partial line. Offsets returned by this package always point at a line
	// boundary or 0, so this only applies to externally supplied offsets.
	if offset > 0 {
		prev := []byte{0}
		if _, err := f.ReadAt(prev, offset-1); err != nil && err != io.EOF {
			return LogResult{}, err
		}
		if prev[0] != '\n' {
			offset, err = skipLogLineRemainder(f, offset, size, int64(maxBytes))
			if err != nil {
				return LogResult{}, err
			}
			if offset >= size {
				return LogResult{Offset: offset}, nil
			}
		}
	}

	readLen := int64(maxBytes)
	if remain := size - offset; remain < readLen {
		readLen = remain
	}
	buf := make([]byte, readLen)
	if _, err := f.ReadAt(buf, offset); err != nil && err != io.EOF {
		return LogResult{}, err
	}

	// Consume only complete lines; leave a trailing partial line for the next poll.
	consumed := int64(0)
	if idx := bytes.LastIndexByte(buf, '\n'); idx >= 0 {
		consumed = int64(idx) + 1
	}
	var raw []string
	if consumed > 0 {
		raw = strings.Split(string(buf[:consumed]), "\n")
		if len(raw) > 0 && raw[len(raw)-1] == "" {
			raw = raw[:len(raw)-1]
		}
	}
	nextOffset := offset + consumed
	if consumed == 0 && readLen == int64(maxBytes) && offset+readLen < size {
		// A single line is larger than the per-request budget; skip past it so
		// the poll cannot stall forever on it.
		nextOffset, err = skipLogLineRemainder(f, offset, size, int64(maxBytes))
		if err != nil {
			return LogResult{}, err
		}
	}
	out := filterLines(raw, q)
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[len(out)-q.Limit:]
	}
	return LogResult{Lines: normalizeLogLines(out), Count: len(out), Offset: nextOffset}, nil
}

// skipLogLineRemainder advances offset to the first byte after the next newline,
// scanning at most maxSkip bytes. It returns end (or size) when no newline is
// found.
func skipLogLineRemainder(f *os.File, offset, size, maxSkip int64) (int64, error) {
	if offset >= size {
		return size, nil
	}
	end := offset + maxSkip
	if end > size {
		end = size
	}
	buf := make([]byte, end-offset)
	if _, err := f.ReadAt(buf, offset); err != nil && err != io.EOF {
		return offset, err
	}
	if idx := bytes.IndexByte(buf, '\n'); idx >= 0 {
		return offset + int64(idx) + 1, nil
	}
	return end, nil
}

func normalizeLogLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = NormalizeLogLine(line)
	}
	return out
}

func filterLines(lines []string, q LogQuery) []string {
	var out []string
	for _, line := range lines {
		if matchLogLine(line, q) {
			out = append(out, line)
		}
	}
	return out
}

func fileSize(path string) (int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// LogFileSize returns the byte size of a log file (0 if missing).
func LogFileSize(path string) (int64, error) {
	if strings.TrimSpace(path) == "" {
		return 0, nil
	}
	size, err := fileSize(path)
	if err != nil && os.IsNotExist(err) {
		return 0, nil
	}
	return size, err
}

// tailLogFile returns up to limit trailing lines of path using a bounded tail
// read (see tailFilteredLines). It used to scan the entire file into memory,
// which turned large access logs into multi-GB allocations.
func tailLogFile(path string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > maxLogTailLines {
		limit = maxLogTailLines
	}
	return tailFilteredLines(path, limit, maxLogTailScanBytes, nil)
}

// DistinctHosts extracts unique host values from the access log (last 5000 lines).
func (l *Logs) DistinctHosts() ([]string, error) {
	path := strings.TrimSpace(l.accessPath)
	if path == "" {
		return nil, nil
	}
	allLines, err := tailLogFile(path, 5000)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	for _, line := range allLines {
		if entry, ok := parseAccessLine(line); ok && entry.Host != "" {
			seen[entry.Host] = struct{}{}
		}
	}

	hosts := make([]string, 0, len(seen))
	for h := range seen {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	return hosts, nil
}

// LogContextEntry is one line shown around a parse issue in admin UI.
type LogContextEntry struct {
	Line   string `json:"line"`
	Match  bool   `json:"match"`
	Parsed bool   `json:"parsed"`
}

// AccessLogContextForFingerprint returns surrounding access.log lines for a parse issue fingerprint.
func (l *Logs) AccessLogContextForFingerprint(fingerprint string, before, after int) ([]LogContextEntry, error) {
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" || l == nil {
		return nil, nil
	}
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	lines, err := l.TailAccess(8000)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, nil
	}

	matchIdx := -1
	for i, line := range lines {
		if fingerprintAccessLogLine(line) == fingerprint {
			matchIdx = i
		}
	}
	if matchIdx < 0 {
		return nil, nil
	}

	start := matchIdx - before
	if start < 0 {
		start = 0
	}
	end := matchIdx + after + 1
	if end > len(lines) {
		end = len(lines)
	}

	out := make([]LogContextEntry, 0, end-start)
	for i := start; i < end; i++ {
		_, parsed := parseAccessLine(lines[i])
		out = append(out, LogContextEntry{
			Line:   NormalizeLogLine(lines[i]),
			Match:  i == matchIdx,
			Parsed: parsed,
		})
	}
	return out, nil
}

func matchLogLine(line string, q LogQuery) bool {
	low := strings.ToLower(line)
	if q.Host != "" && !strings.Contains(low, strings.ToLower(q.Host)) {
		return false
	}
	if q.Path != "" && q.Kind == LogAccess {
		entry, ok := parseAccessLine(line)
		if !ok {
			return false
		}
		if q.Path == "/" {
			if entry.Path != "/" {
				return false
			}
		} else if !strings.HasPrefix(entry.Path, q.Path) {
			return false
		}
	}
	if q.Q != "" && !strings.Contains(low, strings.ToLower(q.Q)) {
		return false
	}
	if q.Kind == LogAccess && q.CacheHit != "" {
		want := "cache_hit=" + q.CacheHit
		if !strings.Contains(line, want) {
			return false
		}
	}
	if q.Kind == LogAccess && q.WAFBlock != "" {
		want := "waf_block=" + q.WAFBlock
		if !strings.Contains(line, want) {
			return false
		}
	}
	if q.Kind == LogError || q.Status == "" {
		return true
	}
	if q.Status != "" {
		if !strings.Contains(line, " "+q.Status) && !strings.Contains(line, "\""+q.Status) {
			found := false
			for i := 0; i < len(line)-3; i++ {
				if line[i] == '"' && len(line) > i+4 && line[i+1] >= '0' && line[i+1] <= '9' {
					if string(line[i+1]) == q.Status {
						found = true
						break
					}
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}
