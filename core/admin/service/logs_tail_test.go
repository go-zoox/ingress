package service

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeTestLog(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func numberedTestLines(n int) []string {
	lines := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("line-%06d", i))
	}
	return lines
}

func testAccessLine(host string) string {
	return fmt.Sprintf(`2026/02/21 12:59:02 198.51.100.22 %s -> httpbin.org:443 "GET / HTTP/1.1" 200 24ms cache_hit=0`, host)
}

func TestTailLogFile_ReturnsOnlyLastLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, numberedTestLines(500))

	got, err := tailLogFile(path, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"line-000496", "line-000497", "line-000498", "line-000499", "line-000500"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTailLogFile_EdgeCases(t *testing.T) {
	dir := t.TempDir()

	got, err := tailLogFile(filepath.Join(dir, "missing.log"), 10)
	if err != nil || got != nil {
		t.Fatalf("missing file: got=%v err=%v", got, err)
	}

	empty := filepath.Join(dir, "empty.log")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := tailLogFile(empty, 10); err != nil || got != nil {
		t.Fatalf("empty file: got=%v err=%v", got, err)
	}

	// A file that does not end with a newline: the final line is still returned.
	noTrailing := filepath.Join(dir, "no-trailing.log")
	if err := os.WriteFile(noTrailing, []byte("a\nb\nc"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = tailLogFile(noTrailing, 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "b,c" {
		t.Fatalf("got %v, want [b c]", got)
	}
}

func TestTailFilteredLines_BoundedByScanBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, numberedTestLines(5000))

	// 4096 bytes cannot cover 5000 lines of 12 bytes; the reader must stay
	// within its window and still return a suffix of complete lines.
	got, err := tailFilteredLines(path, 5000, 4096, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("expected some trailing lines within the budget")
	}
	if len(got) >= 5000 {
		t.Fatalf("expected a bounded window, got all %d lines", len(got))
	}
	for i, line := range got {
		if len(line) != len("line-000001") || !strings.HasPrefix(line, "line-") {
			t.Fatalf("partial or invalid line at %d: %q", i, line)
		}
		if i > 0 && got[i-1] >= line {
			t.Fatalf("lines out of order: %q then %q", got[i-1], line)
		}
	}
	if got[len(got)-1] != "line-005000" {
		t.Fatalf("last line = %q, want line-005000", got[len(got)-1])
	}
}

func TestTailFilteredLines_KeepSkipsNoiseWithinBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	var lines []string
	for i := 0; i < 200; i++ {
		lines = append(lines, fmt.Sprintf("noise-%04d", i))
	}
	lines = append(lines, testAccessLine("waf-demo.example.com"), "noise-tail-1", "noise-tail-2")
	writeTestLog(t, path, lines)

	keep := func(line string) bool {
		_, ok := parseAccessLine(line)
		return ok
	}
	got, err := tailFilteredLines(path, 10, 64<<10, keep)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "waf-demo.example.com") {
		t.Fatalf("got %v, want the single ingress line", got)
	}
}

func TestTailFilteredLines_DoesNotScanBeyondBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	lines := []string{testAccessLine("old.example.com")}
	for i := 0; i < 500; i++ {
		lines = append(lines, fmt.Sprintf("noise-%04d", i))
	}
	lines = append(lines, testAccessLine("new.example.com"))
	writeTestLog(t, path, lines)

	keep := func(line string) bool {
		_, ok := parseAccessLine(line)
		return ok
	}
	got, err := tailFilteredLines(path, 10, 1024, keep)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "new.example.com") {
		t.Fatalf("got %v, want only the newest ingress line inside the budget", got)
	}
}

func TestTailFilteredLines_MemoryBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	var b strings.Builder
	line := strings.Repeat("x", 100)
	for b.Len() < 4<<20 {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := tailFilteredLines(path, 10, 256<<10, nil)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Fatalf("got %d lines, want 10", len(got))
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 2<<20 {
		t.Fatalf("tail read allocated %d bytes with a 256KiB budget (whole-file read regression?)", alloc)
	}
}

func TestTailSinceOffset_BoundedProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, numberedTestLines(2000))

	var got []string
	offset := int64(0)
	for i := 0; i < 5000; i++ {
		res, err := tailSinceOffsetWithBudget(path, LogQuery{Kind: LogAccess, Limit: 5000, Offset: offset}, 512)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, res.Lines...)
		if res.Offset == offset {
			break
		}
		offset = res.Offset
	}
	if len(got) != 2000 {
		t.Fatalf("incremental read returned %d lines, want 2000", len(got))
	}
	for i, line := range got {
		if want := fmt.Sprintf("line-%06d", i+1); line != want {
			t.Fatalf("line %d = %q, want %q", i, line, want)
		}
	}
}

func TestSearch_SnapshotAndIncremental(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "access.log")
	writeTestLog(t, path, []string{"a1", "a2", "a3"})
	logs := &Logs{accessPath: path}

	snap, err := logs.Search(LogQuery{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(snap.Lines, ",") != "a2,a3" {
		t.Fatalf("snapshot lines = %v", snap.Lines)
	}
	size, _ := fileSize(path)
	if snap.Offset != size {
		t.Fatalf("snapshot offset = %d, want %d", snap.Offset, size)
	}

	// Nothing appended: no lines, same offset.
	empty, err := logs.Search(LogQuery{Offset: snap.Offset})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Lines) != 0 || empty.Offset != snap.Offset {
		t.Fatalf("idle incremental = %+v", empty)
	}

	// Append complete lines.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("a4\na5\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	inc, err := logs.Search(LogQuery{Offset: snap.Offset})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(inc.Lines, ",") != "a4,a5" {
		t.Fatalf("incremental lines = %v", inc.Lines)
	}
	if inc.Offset <= snap.Offset {
		t.Fatalf("incremental offset did not advance: %d -> %d", snap.Offset, inc.Offset)
	}

	// A trailing partial line is not emitted until its newline arrives.
	f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("a6"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	partial, err := logs.Search(LogQuery{Offset: inc.Offset})
	if err != nil {
		t.Fatal(err)
	}
	if len(partial.Lines) != 0 || partial.Offset != inc.Offset {
		t.Fatalf("partial line should not be consumed: %+v", partial)
	}
	f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	done, err := logs.Search(LogQuery{Offset: inc.Offset})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(done.Lines, ",") != "a6" {
		t.Fatalf("completed line = %v", done.Lines)
	}
}

func TestSearch_MidLineOffsetDoesNotEmitPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, []string{"first-line", "second-line", "third-line", "fourth-line"})
	logs := &Logs{accessPath: path}

	// Point into the middle of the second line.
	mid := int64(len("first-line") + 4)
	res, err := logs.Search(LogQuery{Offset: mid})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Lines, ",") != "third-line,fourth-line" {
		t.Fatalf("lines after mid-line offset = %v", res.Lines)
	}
	for _, line := range res.Lines {
		if !strings.HasPrefix(line, "line") && !strings.Contains(line, "-line") {
			t.Fatalf("partial line returned: %q", line)
		}
	}
}

func TestSearch_TruncatedFileResetsOffset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, []string{"old-1", "old-2", "old-3", "old-4"})
	logs := &Logs{accessPath: path}

	snap, err := logs.Search(LogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate rotation/truncation: the file is replaced with a shorter one.
	writeTestLog(t, path, []string{"new-1", "new-2"})
	res, err := logs.Search(LogQuery{Offset: snap.Offset})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Lines, ",") != "new-1,new-2" {
		t.Fatalf("lines after truncation = %v", res.Lines)
	}
	size, _ := fileSize(path)
	if res.Offset != size {
		t.Fatalf("offset = %d, want %d", res.Offset, size)
	}
}

func TestSearch_FiltersStillApply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, []string{
		`2026/02/21 12:59:02 198.51.100.22 a.example.com -> x:80 "GET /ok HTTP/1.1" 200 3ms cache_hit=0`,
		`2026/02/21 12:59:02 198.51.100.22 a.example.com -> x:80 "GET /bad HTTP/1.1" 500 3ms cache_hit=0`,
		`2026/02/21 12:59:02 198.51.100.22 b.example.com -> x:80 "GET /bad2 HTTP/1.1" 502 3ms cache_hit=0`,
	})
	logs := &Logs{accessPath: path}

	res, err := logs.Search(LogQuery{Limit: 10, Status: "5"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) != 2 {
		t.Fatalf("filtered lines = %v, want 2 5xx lines", res.Lines)
	}
	for _, line := range res.Lines {
		if !strings.Contains(line, `" 50`) {
			t.Fatalf("non-5xx line leaked through status filter: %q", line)
		}
	}
}

func TestDistinctHosts_UsesLast5000Lines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	var lines []string
	for i := 0; i < 1000; i++ {
		lines = append(lines, testAccessLine("old.example.com"))
	}
	for i := 0; i < 5000; i++ {
		lines = append(lines, testAccessLine("new.example.com"))
	}
	writeTestLog(t, path, lines)

	logs := &Logs{accessPath: path}
	hosts, err := logs.DistinctHosts()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0] != "new.example.com" {
		t.Fatalf("hosts = %v, want only new.example.com from the last 5000 lines", hosts)
	}
}
