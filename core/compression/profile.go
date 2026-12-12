// Package compression implements static-asset response compression for ingress:
// Accept-Encoding negotiation (br / zstd / gzip / deflate), request/response
// eligibility checks, three-layer config merging, and pooled encoders.
package compression

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-zoox/ingress/core/rule"
)

// Coding is one HTTP content coding.
type Coding string

const (
	// Identity means "no compression".
	Identity Coding = ""
	Brotli   Coding = "br"
	Zstd     Coding = "zstd"
	Gzip     Coding = "gzip"
	Deflate  Coding = "deflate"
)

// DefaultAlgorithms is the built-in server-side preference order.
var DefaultAlgorithms = []Coding{Brotli, Zstd, Gzip, Deflate}

// DefaultStaticExtensions is the built-in static-asset request suffix allowlist.
var DefaultStaticExtensions = []string{
	".html", ".htm", ".css", ".js", ".mjs", ".json", ".map", ".svg",
	".txt", ".xml", ".wasm", ".webmanifest",
}

// Default levels (used when compression.levels omits the coding).
const (
	DefaultBrotliLevel  = 4
	DefaultZstdLevel    = 3
	DefaultGzipLevel    = 5
	DefaultDeflateLevel = 5
)

// DefaultMinSize is the default lower bound for known Content-Length values.
const DefaultMinSize int64 = 1024

// Upstream Accept-Encoding modes.
const (
	UpstreamPassthrough    = "passthrough"
	UpstreamPreferIdentity = "prefer_identity"
)

// ParseCoding parses a YAML/HTTP coding name.
func ParseCoding(s string) (Coding, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "br":
		return Brotli, nil
	case "zstd":
		return Zstd, nil
	case "gzip":
		return Gzip, nil
	case "deflate":
		return Deflate, nil
	}
	return "", fmt.Errorf("unsupported compression algorithm %q (supported: br, zstd, gzip, deflate)", s)
}

// DefaultLevel is the built-in level for a coding.
func DefaultLevel(c Coding) int {
	switch c {
	case Brotli:
		return DefaultBrotliLevel
	case Zstd:
		return DefaultZstdLevel
	case Gzip:
		return DefaultGzipLevel
	case Deflate:
		return DefaultDeflateLevel
	}
	return 0
}

// maxLevel is the highest valid level for a coding; minLevel is the lowest.
func levelRange(c Coding) (min, max int) {
	switch c {
	case Brotli:
		return 0, 11
	case Zstd:
		return 1, 22
	case Gzip, Deflate:
		return 1, 9
	}
	return 0, 0
}

// Profile is the resolved compression policy for one layer scope.
type Profile struct {
	enabled                bool
	algorithms             []Coding
	levels                 map[Coding]int
	minSize                int64
	maxSize                int64
	staticExtensions       []string
	staticGateDisabled     bool
	mimeTypes              []string
	excludePaths           []pathMatcher
	upstreamAcceptEncoding string
}

// Ingress is the compiled compression configuration for the whole config file.
type Ingress struct {
	Global *Profile
	ByRule []*Profile
	ByPath [][]*Profile
}

// For returns the effective profile for a matched rule/path. It falls back to
// the global profile when indices are out of range (for example fallback backend).
func (ing *Ingress) For(ruleIdx, pathIdx int) *Profile {
	if ing == nil {
		return nil
	}
	if ruleIdx >= 0 && ruleIdx < len(ing.ByPath) && pathIdx >= 0 {
		if row := ing.ByPath[ruleIdx]; pathIdx < len(row) {
			return row[pathIdx]
		}
	}
	if ruleIdx >= 0 && ruleIdx < len(ing.ByRule) {
		return ing.ByRule[ruleIdx]
	}
	return ing.Global
}

// Compile validates the compression config and compiles the three layers.
func Compile(global rule.Compression, rules []rule.Rule) (*Ingress, error) {
	gc := mergeCompression(rule.Compression{}, global)
	gp, err := compileProfile(gc)
	if err != nil {
		return nil, fmt.Errorf("compression: %w", err)
	}

	ing := &Ingress{
		Global: gp,
		ByRule: make([]*Profile, len(rules)),
		ByPath: make([][]*Profile, len(rules)),
	}
	for i := range rules {
		merged := mergeCompression(gc, rules[i].Compression)
		rp, err := compileProfile(merged)
		if err != nil {
			return nil, fmt.Errorf("compression: rules[%d]: %w", i, err)
		}
		ing.ByRule[i] = rp
		if len(rules[i].Paths) == 0 {
			continue
		}
		ing.ByPath[i] = make([]*Profile, len(rules[i].Paths))
		for j := range rules[i].Paths {
			mergedPath := mergeCompression(merged, rules[i].Paths[j].Compression)
			pp, err := compileProfile(mergedPath)
			if err != nil {
				return nil, fmt.Errorf("compression: rules[%d].paths[%d]: %w", i, j, err)
			}
			ing.ByPath[i][j] = pp
		}
	}
	return ing, nil
}

// mergeCompression overlays override onto base. Nil pointers/slices inherit;
// exclude_paths is additive (base entries first, so the first match still wins
// within a layer but a lower layer's exclusions always apply).
func mergeCompression(base, override rule.Compression) rule.Compression {
	out := base
	if override.Enabled != nil {
		out.Enabled = override.Enabled
	}
	if override.Algorithms != nil {
		out.Algorithms = override.Algorithms
	}
	out.Levels = mergeCompressionLevels(base.Levels, override.Levels)
	if override.MinSize != nil {
		out.MinSize = override.MinSize
	}
	if override.MaxSize != nil {
		out.MaxSize = override.MaxSize
	}
	if override.StaticExtensions != nil {
		out.StaticExtensions = override.StaticExtensions
	}
	if override.MIMETypes != nil {
		out.MIMETypes = override.MIMETypes
	}
	if len(override.ExcludePaths) > 0 {
		out.ExcludePaths = append(append([]rule.CompressionExcludePath(nil), base.ExcludePaths...), override.ExcludePaths...)
	}
	if strings.TrimSpace(override.UpstreamAcceptEncoding) != "" {
		out.UpstreamAcceptEncoding = override.UpstreamAcceptEncoding
	}
	return out
}

func mergeCompressionLevels(base, override rule.CompressionLevels) rule.CompressionLevels {
	out := base
	if override.Br != nil {
		out.Br = override.Br
	}
	if override.Zstd != nil {
		out.Zstd = override.Zstd
	}
	if override.Gzip != nil {
		out.Gzip = override.Gzip
	}
	if override.Deflate != nil {
		out.Deflate = override.Deflate
	}
	return out
}

func compileProfile(c rule.Compression) (*Profile, error) {
	p := &Profile{
		enabled:                c.Enabled != nil && *c.Enabled,
		levels:                 defaultLevelMap(),
		minSize:                DefaultMinSize,
		upstreamAcceptEncoding: UpstreamPassthrough,
	}

	// algorithms
	if c.Algorithms == nil {
		p.algorithms = append([]Coding(nil), DefaultAlgorithms...)
	} else {
		seen := make(map[Coding]struct{}, len(c.Algorithms))
		for i, raw := range c.Algorithms {
			coding, err := ParseCoding(raw)
			if err != nil {
				return nil, fmt.Errorf("algorithms[%d]: %w", i, err)
			}
			if _, ok := seen[coding]; ok {
				continue
			}
			seen[coding] = struct{}{}
			p.algorithms = append(p.algorithms, coding)
		}
		if len(p.algorithms) == 0 {
			return nil, fmt.Errorf("algorithms must not be empty when set")
		}
	}

	// levels
	for _, override := range []struct {
		coding Coding
		level  *int
	}{
		{Brotli, c.Levels.Br},
		{Zstd, c.Levels.Zstd},
		{Gzip, c.Levels.Gzip},
		{Deflate, c.Levels.Deflate},
	} {
		if override.level == nil {
			continue
		}
		level := *override.level
		lo, hi := levelRange(override.coding)
		if level < lo || level > hi {
			return nil, fmt.Errorf("levels.%s: level %d out of range %d-%d", override.coding, level, lo, hi)
		}
		p.levels[override.coding] = level
	}

	// sizes
	if c.MinSize != nil {
		if *c.MinSize < 0 {
			return nil, fmt.Errorf("min_size must be >= 0")
		}
		p.minSize = *c.MinSize
	}
	if c.MaxSize != nil {
		if *c.MaxSize < 0 {
			return nil, fmt.Errorf("max_size must be >= 0")
		}
		p.maxSize = *c.MaxSize
	}
	if p.maxSize > 0 && p.maxSize < p.minSize {
		return nil, fmt.Errorf("max_size (%d) must be 0 (unlimited) or >= min_size (%d)", p.maxSize, p.minSize)
	}

	// static extensions
	if c.StaticExtensions == nil {
		p.staticExtensions = append([]string(nil), DefaultStaticExtensions...)
	} else if len(*c.StaticExtensions) == 0 {
		p.staticGateDisabled = true
	} else {
		seen := make(map[string]struct{}, len(*c.StaticExtensions))
		for i, raw := range *c.StaticExtensions {
			ext := strings.ToLower(strings.TrimSpace(raw))
			if ext == "" || !strings.HasPrefix(ext, ".") {
				return nil, fmt.Errorf("static_extensions[%d]: %q must start with '.'", i, raw)
			}
			if _, ok := seen[ext]; ok {
				continue
			}
			seen[ext] = struct{}{}
			p.staticExtensions = append(p.staticExtensions, ext)
		}
	}

	// extra MIME types
	for i, raw := range c.MIMETypes {
		mt := normalizeMediaType(raw)
		if mt == "" {
			return nil, fmt.Errorf("mime_types[%d]: must not be empty", i)
		}
		if !strings.Contains(mt, "/") {
			return nil, fmt.Errorf("mime_types[%d]: %q must be a media type such as text/plain", i, raw)
		}
		p.mimeTypes = append(p.mimeTypes, mt)
	}

	// exclude paths
	compiled, err := compileExcludePaths(c.ExcludePaths)
	if err != nil {
		return nil, err
	}
	p.excludePaths = compiled

	// upstream Accept-Encoding mode
	switch mode := strings.ToLower(strings.TrimSpace(c.UpstreamAcceptEncoding)); mode {
	case "":
		// passthrough default
	case UpstreamPassthrough, UpstreamPreferIdentity:
		p.upstreamAcceptEncoding = mode
	default:
		return nil, fmt.Errorf("upstream_accept_encoding must be %q or %q", UpstreamPassthrough, UpstreamPreferIdentity)
	}

	return p, nil
}

func defaultLevelMap() map[Coding]int {
	return map[Coding]int{
		Brotli:  DefaultBrotliLevel,
		Zstd:    DefaultZstdLevel,
		Gzip:    DefaultGzipLevel,
		Deflate: DefaultDeflateLevel,
	}
}

// Enabled reports whether compression is active for this scope.
func (p *Profile) Enabled() bool {
	return p != nil && p.enabled
}

// Level returns the configured level for a coding.
func (p *Profile) Level(c Coding) int {
	if p == nil {
		return DefaultLevel(c)
	}
	if l, ok := p.levels[c]; ok {
		return l
	}
	return DefaultLevel(c)
}

// UpstreamAcceptEncoding returns passthrough or prefer_identity.
func (p *Profile) UpstreamAcceptEncodingMode() string {
	if p == nil || p.upstreamAcceptEncoding == "" {
		return UpstreamPassthrough
	}
	return p.upstreamAcceptEncoding
}

// Algorithms returns the server-side preference order.
func (p *Profile) Algorithms() []Coding {
	if p == nil {
		return nil
	}
	return p.algorithms
}

// Negotiate picks the best coding for the client Accept-Encoding header.
// It returns Identity when no enabled algorithm is acceptable.
func (p *Profile) Negotiate(acceptEncoding string) Coding {
	if p == nil || !p.enabled {
		return Identity
	}
	return negotiate(acceptEncoding, p.algorithms)
}

// ClientAccepts reports whether the client explicitly accepts a stored coding.
// An empty header returns true to keep legacy replay behaviour for cache entries
// that were stored with Content-Encoding before compression existed.
func (p *Profile) ClientAccepts(acceptEncoding string, c Coding) bool {
	if p == nil || c == Identity {
		return true
	}
	if strings.TrimSpace(acceptEncoding) == "" {
		return true
	}
	return qualityFor(parseAcceptEncoding(acceptEncoding), string(c)) > 0
}

// StaticRequest reports whether the request path is a compressible static asset.
func (p *Profile) StaticRequest(path string) bool {
	if p == nil || !p.enabled {
		return false
	}
	if !isCanonicalPath(path) {
		return false
	}
	if p.excluded(path) {
		return false
	}
	if p.staticGateDisabled {
		return true
	}
	return p.extensionAllowed(path)
}

// StaticFile behaves like StaticRequest but uses the served file extension
// (for file_server handlers, where the request path may be "/" but the served
// file is index.html).
func (p *Profile) StaticFile(path, ext string) bool {
	if p == nil || !p.enabled {
		return false
	}
	if !isCanonicalPath(path) {
		return false
	}
	if p.excluded(path) {
		return false
	}
	if p.staticGateDisabled {
		return true
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return false
	}
	return p.extensionAllowed(ext)
}

func (p *Profile) extensionAllowed(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range p.staticExtensions {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func (p *Profile) excluded(path string) bool {
	for _, m := range p.excludePaths {
		if m.matches(path) {
			return true
		}
	}
	return false
}

// ResponseCompressible reports whether an upstream/file response may be
// compressed: status 200, not already encoded, compressible media type,
// no no-transform/Range/Trailer, and within size bounds when known.
func (p *Profile) ResponseCompressible(status int, header http.Header) bool {
	if p == nil || !p.enabled {
		return false
	}
	if status != http.StatusOK {
		return false
	}
	ce := strings.TrimSpace(header.Get("Content-Encoding"))
	if ce != "" && !strings.EqualFold(ce, "identity") {
		return false
	}
	if strings.TrimSpace(header.Get("Content-Range")) != "" {
		return false
	}
	if strings.TrimSpace(header.Get("Trailer")) != "" {
		return false
	}
	if cacheControlHasNoTransform(strings.Join(header.Values("Cache-Control"), ",")) {
		return false
	}
	if !CompressibleContentType(header.Get("Content-Type"), p.mimeTypes) {
		return false
	}
	if cl := strings.TrimSpace(header.Get("Content-Length")); cl != "" {
		n, err := strconv.ParseInt(cl, 10, 64)
		if err != nil || n < 0 {
			return false
		}
		if n < p.minSize {
			return false
		}
		if p.maxSize > 0 && n > p.maxSize {
			return false
		}
	}
	return true
}

// SizeEligible reports whether a known identity body length is within the
// configured [min_size, max_size] bounds.
func (p *Profile) SizeEligible(length int64) bool {
	if p == nil {
		return false
	}
	if p.minSize > 0 && length < p.minSize {
		return false
	}
	if p.maxSize > 0 && length > p.maxSize {
		return false
	}
	return true
}

// UpstreamEncoded reports whether the upstream response already carries a
// content coding (the caller should pass it through untouched).
func UpstreamEncoded(header http.Header) bool {
	ce := strings.TrimSpace(header.Get("Content-Encoding"))
	return ce != "" && !strings.EqualFold(ce, "identity")
}

// StoredCoding parses a Content-Encoding value of a cached entry into a Coding.
// Multi-valued or unknown codings return Identity, false.
func StoredCoding(header http.Header) (Coding, bool) {
	ce := strings.TrimSpace(header.Get("Content-Encoding"))
	if ce == "" || strings.EqualFold(ce, "identity") {
		return Identity, true
	}
	if strings.Contains(ce, ",") {
		return Identity, false
	}
	coding, err := ParseCoding(ce)
	if err != nil {
		return Identity, false
	}
	return coding, true
}

// CompressibleContentType reports whether a media type benefits from compression.
// extra lists additional media types the operator explicitly allowed; they win
// over the built-in binary/compressed blacklist, but text/event-stream is always
// rejected (SSE must stay readable and unbuffered).
func CompressibleContentType(contentType string, extra []string) bool {
	mt := normalizeMediaType(contentType)
	if mt == "" {
		return false
	}
	if mt == "text/event-stream" {
		return false
	}
	for _, e := range extra {
		if normalizeMediaType(e) == mt {
			return true
		}
	}
	if _, never := neverCompressTypes[mt]; never {
		return false
	}
	if strings.HasPrefix(mt, "text/") {
		return true
	}
	if _, ok := compressibleTypes[mt]; ok {
		return true
	}
	// Structured suffixes such as application/vnd.api+json.
	if strings.HasPrefix(mt, "application/") && (strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml")) {
		return true
	}
	if strings.HasPrefix(mt, "image/") && strings.HasSuffix(mt, "+xml") {
		return true
	}
	return false
}

var compressibleTypes = map[string]struct{}{
	"application/javascript":    {},
	"application/x-javascript":  {},
	"application/ecmascript":    {},
	"application/json":          {},
	"application/ld+json":       {},
	"application/manifest+json": {},
	"application/xml":           {},
	"application/xhtml+xml":     {},
	"application/rss+xml":       {},
	"application/atom+xml":      {},
	"application/wasm":          {},
	"application/graphql":       {},
	"application/x-ndjson":      {},
	"application/vnd.api+json":  {},
	"image/svg+xml":             {},
}

var neverCompressTypes = map[string]struct{}{
	"application/octet-stream":      {},
	"application/zip":               {},
	"application/gzip":              {},
	"application/x-gzip":            {},
	"application/x-7z-compressed":   {},
	"application/x-rar-compressed":  {},
	"application/x-tar":             {},
	"application/pdf":               {},
	"application/br":                {},
	"application/zstd":              {},
	"application/x-brotli":          {},
	"application/x-zstd":            {},
	"application/vnd.rar":           {},
	"application/x-xz":              {},
	"application/x-bzip2":           {},
	"application/vnd.ms-fontobject": {},
	"application/font-woff":         {},
	"application/font-woff2":        {},
	"application/x-font-woff":       {},
	"application/x-font-ttf":        {},
	"application/x-font-opentype":   {},
}

func normalizeMediaType(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, ';'); i >= 0 {
		v = v[:i]
	}
	return strings.ToLower(strings.TrimSpace(v))
}

func cacheControlHasNoTransform(cc string) bool {
	for _, part := range strings.Split(cc, ",") {
		directive := strings.TrimSpace(part)
		if i := strings.IndexByte(directive, '='); i >= 0 {
			directive = directive[:i]
		}
		if strings.EqualFold(strings.TrimSpace(directive), "no-transform") {
			return true
		}
	}
	return false
}

// isCanonicalPath mirrors the auth.exclude_paths fail-closed checks.
func isCanonicalPath(path string) bool {
	if path == "" || path[0] != '/' {
		return false
	}
	if strings.ContainsAny(path, "\\\x00") {
		return false
	}
	if strings.Contains(path, "//") {
		return false
	}
	if strings.ContainsAny(path, "?#") {
		return false
	}
	lower := strings.ToLower(path)
	for _, bad := range []string{"%2e", "%2f", "%5c"} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ---- exclude path matchers ----

const excludeRegexpMetachars = `()[]^$|+?\`

const (
	matchExact = iota
	matchPrefix
	matchRegexp
)

type pathMatcher struct {
	kind    int
	exact   string
	prefix  string
	re      *regexp.Regexp
	pattern string
}

func (m pathMatcher) matches(path string) bool {
	switch m.kind {
	case matchExact:
		return path == m.exact
	case matchPrefix:
		return strings.HasPrefix(path, m.prefix)
	case matchRegexp:
		return m.re != nil && m.re.MatchString(path)
	}
	return false
}

func compileExcludePaths(entries []rule.CompressionExcludePath) ([]pathMatcher, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	out := make([]pathMatcher, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for i, entry := range entries {
		match := strings.TrimSpace(entry.Match)
		if match == "" {
			return nil, fmt.Errorf("exclude_paths[%d]: match is required", i)
		}
		declared := strings.ToLower(strings.TrimSpace(entry.MatchType))
		matchType := declared
		if declared == "" || declared == "auto" {
			matchType = inferExcludeMatchType(match)
		}
		key := matchType + "\x00" + match
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("exclude_paths[%d]: duplicate entry %q (%s)", i, match, matchType)
		}
		seen[key] = struct{}{}

		m := pathMatcher{pattern: match}
		switch matchType {
		case "exact":
			if !isCanonicalPath(match) {
				return nil, fmt.Errorf("exclude_paths[%d]: %q is not a canonical path (must start with '/', no query/hash, no '\\\\', NUL, '//', '.'/'..' segments or %%2e/%%2f/%%5c escapes)", i, match)
			}
			m.kind = matchExact
			m.exact = match
		case "prefix":
			prefix := strings.TrimSuffix(match, "*")
			if prefix == "" {
				prefix = "/"
			}
			if !isCanonicalPath(prefix) {
				return nil, fmt.Errorf("exclude_paths[%d]: %q is not a canonical path (must start with '/', no query/hash, no '\\\\', NUL, '//', '.'/'..' segments or %%2e/%%2f/%%5c escapes)", i, match)
			}
			m.kind = matchPrefix
			m.prefix = prefix
		case "regexp", "regex":
			re, err := regexp.Compile(match)
			if err != nil {
				return nil, fmt.Errorf("exclude_paths[%d]: invalid regexp %q: %w", i, match, err)
			}
			m.kind = matchRegexp
			m.re = re
		default:
			return nil, fmt.Errorf("exclude_paths[%d]: unsupported match_type %q (use auto, exact, prefix, or regexp)", i, entry.MatchType)
		}
		out = append(out, m)
	}
	return out, nil
}

func inferExcludeMatchType(match string) string {
	if strings.ContainsAny(match, excludeRegexpMetachars) {
		return "regexp"
	}
	if strings.HasSuffix(match, "/") || strings.HasSuffix(match, "*") {
		return "prefix"
	}
	return "exact"
}
