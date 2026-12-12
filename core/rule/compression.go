package rule

// Compression configures static-asset response compression (br / zstd / gzip / deflate).
//
// It is a three-layer setting: the global `compression:` block is the baseline,
// rules[].compression overrides it for one route, and rules[].paths[].compression
// overrides it for one path entry. Each layer only overrides the fields it sets;
// nil / empty pointers and slices inherit the lower layer, while an explicit
// `enabled: false` disables compression for that scope.
//
// The feature is off unless `enabled: true` is set somewhere in the merged result.
type Compression struct {
	// Enabled turns static-asset response compression on. Omitted at a lower
	// layer means "inherit"; explicit false disables it for that scope.
	Enabled *bool `config:"enabled"`

	// Algorithms is the server-side preference order, for example
	// [br, zstd, gzip, deflate]. The client Accept-Encoding q-values always win;
	// this order is only the tie-breaker for equal q-values.
	// Empty means the built-in order br, zstd, gzip, deflate.
	Algorithms []string `config:"algorithms"`

	// Levels overrides the per-coding compression level. A nil field inherits
	// the lower layer; fields left nil everywhere use the built-in defaults
	// (br=4, zstd=3, gzip=5, deflate=5). It is a fixed struct instead of a map
	// because the go-zoox/tag YAML decoder cannot decode mappings into
	// map[string]int.
	Levels CompressionLevels `config:"levels"`

	// MinSize skips responses whose known Content-Length is below this many
	// bytes. Default 1024. 0 disables the lower bound.
	MinSize *int64 `config:"min_size"`

	// MaxSize skips responses whose known Content-Length exceeds this many
	// bytes. Default 0 (unlimited).
	MaxSize *int64 `config:"max_size"`

	// StaticExtensions is the request-path suffix allowlist used to identify
	// static assets. Omitted (nil) means the built-in list
	// (.html .htm .css .js .mjs .json .map .svg .txt .xml .wasm .webmanifest).
	// An explicit empty list means "do not gate on the request suffix"
	// (Content-Type checks still apply). It is a pointer so YAML can express the
	// three states (omitted / inherited / explicitly empty) — a plain []string
	// decodes an empty YAML list to nil, losing the "explicit empty" intent.
	StaticExtensions *[]string `config:"static_extensions"`

	// MIMETypes additionally allows response Content-Types beyond the built-in
	// compressible list. Built-in binary / already-compressed types always win.
	MIMETypes []string `config:"mime_types"`

	// ExcludePaths is an ordered path list; the first match skips compression.
	// Entries are either a scalar (auto match type) or {match, match_type}.
	ExcludePaths []CompressionExcludePath `config:"exclude_paths"`

	// UpstreamAcceptEncoding controls what ingress sends to the upstream:
	//
	//   - passthrough (default): keep the client Accept-Encoding. If the upstream
	//     already compresses, the response is passed through untouched (saves CPU);
	//     br/zstd are only used when the upstream does not compress.
	//   - prefer_identity: for requests that match the compression policy, send
	//     Accept-Encoding: identity upstream so ingress itself picks the best
	//     coding for the client (typically needed for br/zstd to take effect).
	UpstreamAcceptEncoding string `config:"upstream_accept_encoding"`
}

// CompressionLevels holds the per-coding levels of a `levels:` block.
//
// The zero value (all nil) means "no override". Fields are pointers so a
// higher layer overrides only the codings it sets and the rest are inherited
// from the lower layer.
type CompressionLevels struct {
	Br      *int `config:"br"`
	Zstd    *int `config:"zstd"`
	Gzip    *int `config:"gzip"`
	Deflate *int `config:"deflate"`
}

// CompressionExcludePath is one ordered path matcher that skips compression.
type CompressionExcludePath struct {
	// Match is the pattern matched against the request path (no query string,
	// case-sensitive).
	Match string `config:"match"`
	// MatchType is auto (default), exact, prefix, or regexp. Auto infers the
	// same way as auth.exclude_paths: regexp metacharacters → regexp, a
	// trailing "/" or "*" → prefix ("*" stripped), otherwise exact.
	MatchType string `config:"match_type"`
}
