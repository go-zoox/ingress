package compression

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/go-zoox/ingress/core/rule"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zlib"
	"github.com/klauspost/compress/zstd"
)

func TestNegotiate(t *testing.T) {
	algos := []Coding{Brotli, Zstd, Gzip, Deflate}
	cases := []struct {
		name   string
		header string
		want   Coding
	}{
		{"browser typical", "gzip, deflate, br, zstd", Brotli},
		{"empty means identity", "", Identity},
		{"gzip only", "gzip", Gzip},
		{"q prefers zstd", "br;q=0.5, zstd;q=1.0, gzip;q=0.8", Zstd},
		{"q prefers gzip over br", "br;q=0.2, gzip;q=0.9", Gzip},
		{"explicit zero disables br", "br;q=0, zstd;q=0, gzip;q=1", Gzip},
		{"star fallback", "*", Brotli},
		{"star with br zero", "br;q=0, *;q=0.5", Zstd},
		{"unknown coding ignored", "compress, gzip", Gzip},
		{"malformed q ignored", "gzip;q=bogus, deflate", Deflate},
		{"out of range q ignored", "gzip;q=2", Identity},
		{"spaces and case", " GZIP ; Q=1.0 ", Gzip},
		{"identity only", "identity", Identity},
		{"tie uses server order", "gzip, zstd", Zstd},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := negotiate(tc.header, algos); got != tc.want {
				t.Fatalf("negotiate(%q) = %q, want %q", tc.header, got, tc.want)
			}
		})
	}
}

func TestIsAcceptable(t *testing.T) {
	if IsAcceptable("", Gzip) {
		t.Fatal("empty Accept-Encoding must not accept gzip")
	}
	if IsAcceptable("gzip;q=0", Gzip) {
		t.Fatal("q=0 must not be acceptable")
	}
	if !IsAcceptable("br;q=0.5", Brotli) {
		t.Fatal("br should be acceptable")
	}
}

func TestCompressBufferRoundTrip(t *testing.T) {
	payload := []byte(strings.Repeat("hello static asset compression ", 512))
	for _, coding := range DefaultAlgorithms {
		t.Run(string(coding), func(t *testing.T) {
			encoded, err := CompressBuffer(coding, DefaultLevel(coding), payload)
			if err != nil {
				t.Fatalf("CompressBuffer: %v", err)
			}
			if len(encoded) == 0 {
				t.Fatal("empty encoded output")
			}
			var reader io.Reader
			switch coding {
			case Gzip:
				r, err := gzip.NewReader(bytes.NewReader(encoded))
				if err != nil {
					t.Fatalf("gzip reader: %v", err)
				}
				defer r.Close()
				reader = r
			case Deflate:
				r, err := zlib.NewReader(bytes.NewReader(encoded))
				if err != nil {
					t.Fatalf("zlib reader: %v", err)
				}
				defer r.Close()
				reader = r
			case Brotli:
				reader = brotli.NewReader(bytes.NewReader(encoded))
			case Zstd:
				r, err := zstd.NewReader(bytes.NewReader(encoded))
				if err != nil {
					t.Fatalf("zstd reader: %v", err)
				}
				defer r.Close()
				reader = r
			}
			got, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("round trip mismatch: got %d bytes, want %d", len(got), len(payload))
			}
		})
	}
}

func TestCompressBufferPoolReuse(t *testing.T) {
	payload := []byte(strings.Repeat("reuse ", 1000))
	for i := 0; i < 5; i++ {
		encoded, err := CompressBuffer(Gzip, 5, payload)
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		r, err := gzip.NewReader(bytes.NewReader(encoded))
		if err != nil {
			t.Fatalf("iteration %d reader: %v", i, err)
		}
		got, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatalf("iteration %d read: %v", i, err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("iteration %d round trip mismatch", i)
		}
	}
}

func TestNewReadCloserRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte("streaming chunk data "), 4096)
	for _, coding := range DefaultAlgorithms {
		t.Run(string(coding), func(t *testing.T) {
			rc, err := NewReadCloser(coding, DefaultLevel(coding), io.NopCloser(bytes.NewReader(payload)))
			if err != nil {
				t.Fatalf("NewReadCloser: %v", err)
			}
			encoded, err := io.ReadAll(rc)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if err := rc.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			if err := rc.Close(); err != nil {
				t.Fatalf("second close: %v", err)
			}

			var decoded []byte
			switch coding {
			case Gzip:
				r, err := gzip.NewReader(bytes.NewReader(encoded))
				if err != nil {
					t.Fatalf("gzip reader: %v", err)
				}
				decoded, err = io.ReadAll(r)
				_ = r.Close()
				if err != nil {
					t.Fatalf("gzip decode: %v", err)
				}
			case Deflate:
				r, err := zlib.NewReader(bytes.NewReader(encoded))
				if err != nil {
					t.Fatalf("zlib reader: %v", err)
				}
				decoded, err = io.ReadAll(r)
				_ = r.Close()
				if err != nil {
					t.Fatalf("zlib decode: %v", err)
				}
			case Brotli:
				decoded, err = io.ReadAll(brotli.NewReader(bytes.NewReader(encoded)))
				if err != nil {
					t.Fatalf("brotli decode: %v", err)
				}
			case Zstd:
				r, err := zstd.NewReader(bytes.NewReader(encoded))
				if err != nil {
					t.Fatalf("zstd reader: %v", err)
				}
				decoded, err = io.ReadAll(r)
				r.Close()
				if err != nil {
					t.Fatalf("zstd decode: %v", err)
				}
			}
			if !bytes.Equal(decoded, payload) {
				t.Fatalf("stream round trip mismatch: got %d bytes, want %d", len(decoded), len(payload))
			}
		})
	}
}

func boolPtr(v bool) *bool             { return &v }
func int64Ptr(v int64) *int64          { return &v }
func intPtr(v int) *int                { return &v }
func strSlicePtr(v []string) *[]string { return &v }

func TestCompileDefaultsAndLayers(t *testing.T) {
	ing, err := Compile(rule.Compression{Enabled: boolPtr(true)}, []rule.Rule{
		{Host: "a.example.com"},
		{
			Host: "b.example.com",
			Compression: rule.Compression{
				MinSize: int64Ptr(0),
			},
			Paths: []rule.Path{
				{Path: "/assets/", Compression: rule.Compression{
					Algorithms: []string{"gzip"},
					Levels:     rule.CompressionLevels{Gzip: intPtr(9)},
				}},
			},
		},
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !ing.Global.Enabled() {
		t.Fatal("global enabled expected")
	}
	if got := ing.Global.Level(Gzip); got != DefaultGzipLevel {
		t.Fatalf("default gzip level = %d", got)
	}
	ruleProfile := ing.For(0, -1)
	if ruleProfile == nil || ruleProfile.minSize != DefaultMinSize {
		t.Fatalf("rule 0 should inherit defaults")
	}
	pathProfile := ing.For(1, 0)
	if pathProfile == nil || len(pathProfile.Algorithms()) != 1 || pathProfile.Algorithms()[0] != Gzip {
		t.Fatalf("path override algorithms not applied: %#v", pathProfile.Algorithms())
	}
	if got := pathProfile.Level(Gzip); got != 9 {
		t.Fatalf("path override gzip level = %d, want 9", got)
	}
	if got := pathProfile.Level(Brotli); got != DefaultBrotliLevel {
		t.Fatalf("path should inherit brotli level, got %d", got)
	}
	// Rule-level min_size inherited by path.
	if pathProfile.minSize != 0 {
		t.Fatalf("path should inherit rule min_size=0, got %d", pathProfile.minSize)
	}
}

func TestCompileDisabledByDefault(t *testing.T) {
	ing, err := Compile(rule.Compression{}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if ing.Global.Enabled() {
		t.Fatal("compression must default to disabled")
	}
	if got := ing.Global.Negotiate("br"); got != Identity {
		t.Fatalf("disabled profile must return identity, got %q", got)
	}
}

func TestCompileRuleDisableOverride(t *testing.T) {
	ing, err := Compile(rule.Compression{Enabled: boolPtr(true)}, []rule.Rule{
		{Host: "off.example.com", Compression: rule.Compression{Enabled: boolPtr(false)}},
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !ing.Global.Enabled() || ing.For(0, -1).Enabled() {
		t.Fatal("rule-level enabled:false must override global")
	}
}

func TestCompileValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		cfg  rule.Compression
	}{
		{"unknown algorithm", rule.Compression{Algorithms: []string{"snappy"}}},
		{"empty algorithms", rule.Compression{Algorithms: []string{}}},
		{"br level too high", rule.Compression{Levels: rule.CompressionLevels{Br: intPtr(12)}}},
		{"gzip level zero", rule.Compression{Levels: rule.CompressionLevels{Gzip: intPtr(0)}}},
		{"zstd level too high", rule.Compression{Levels: rule.CompressionLevels{Zstd: intPtr(23)}}},
		{"negative min", rule.Compression{MinSize: int64Ptr(-1)}},
		{"max below min", rule.Compression{MinSize: int64Ptr(1024), MaxSize: int64Ptr(10)}},
		{"extension without dot", rule.Compression{StaticExtensions: strSlicePtr([]string{"html"})}},
		{"bad upstream mode", rule.Compression{UpstreamAcceptEncoding: "gzip"}},
		{"bad exclude match type", rule.Compression{ExcludePaths: []rule.CompressionExcludePath{{Match: "/a", MatchType: "glob"}}}},
		{"bad exclude regexp", rule.Compression{ExcludePaths: []rule.CompressionExcludePath{{Match: "(", MatchType: "regexp"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Compile(tc.cfg, nil); err == nil {
				t.Fatalf("expected validation error for %+v", tc.cfg)
			}
		})
	}
}

func TestStaticRequest(t *testing.T) {
	p, err := compileProfile(rule.Compression{Enabled: boolPtr(true)})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	yes := []string{"/app.css", "/assets/main.js", "/data.json", "/favicon.svg", "/font.wasm"}
	for _, path := range yes {
		if !p.StaticRequest(path) {
			t.Fatalf("%q should be a static request", path)
		}
	}
	no := []string{"/", "/api/users", "/img/logo.png", "//evil/app.css", "/a/../app.css", "/app.css%2e"}
	for _, path := range no {
		if p.StaticRequest(path) {
			t.Fatalf("%q should not be a static request", path)
		}
	}
	if p.StaticFile("/", ".html") != true {
		t.Fatal("file_server index.html at / should be static")
	}
	if p.StaticFile("/", "") {
		t.Fatal("empty extension file should not be static")
	}
}

func TestExcludePaths(t *testing.T) {
	p, err := compileProfile(rule.Compression{
		Enabled: boolPtr(true),
		ExcludePaths: []rule.CompressionExcludePath{
			{Match: "/assets/vendor/"},
			{Match: "/big/*"},
			{Match: `^/api/.*\.js$`},
			{Match: "/exact.json"},
		},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	for _, path := range []string{"/assets/vendor/lib.js", "/big/app.css", "/api/x.js", "/exact.json"} {
		if p.StaticRequest(path) {
			t.Fatalf("%q should be excluded", path)
		}
	}
	if !p.StaticRequest("/assets/app.js") {
		t.Fatal("/assets/app.js should still compress")
	}
}

func TestResponseCompressible(t *testing.T) {
	p, err := compileProfile(rule.Compression{Enabled: boolPtr(true)})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	base := http.Header{}
	base.Set("Content-Type", "text/css; charset=utf-8")
	base.Set("Content-Length", "4096")
	if !p.ResponseCompressible(200, base) {
		t.Fatal("text/css 200 should be compressible")
	}
	encoded := base.Clone()
	encoded.Set("Content-Encoding", "gzip")
	if p.ResponseCompressible(200, encoded) {
		t.Fatal("already encoded response must not be compressed")
	}
	png := base.Clone()
	png.Set("Content-Type", "image/png")
	if p.ResponseCompressible(200, png) {
		t.Fatal("png must not be compressed")
	}
	sse := base.Clone()
	sse.Set("Content-Type", "text/event-stream")
	if p.ResponseCompressible(200, sse) {
		t.Fatal("sse must not be compressed")
	}
	small := base.Clone()
	small.Set("Content-Length", "100")
	if p.ResponseCompressible(200, small) {
		t.Fatal("below min_size must not be compressed")
	}
	noTransform := base.Clone()
	noTransform.Set("Cache-Control", "public, no-transform")
	if p.ResponseCompressible(200, noTransform) {
		t.Fatal("no-transform must not be compressed")
	}
	if p.ResponseCompressible(206, base) {
		t.Fatal("206 must not be compressed")
	}
}

func TestCompressibleContentTypeExtra(t *testing.T) {
	if !CompressibleContentType("text/plain; charset=utf-8", nil) {
		t.Fatal("text/plain should be compressible")
	}
	if CompressibleContentType("text/event-stream", nil) {
		t.Fatal("event-stream must never be compressible")
	}
	if CompressibleContentType("application/octet-stream", nil) {
		t.Fatal("octet-stream must not be compressible")
	}
	if !CompressibleContentType("application/vnd.api+json", nil) {
		t.Fatal("+json should be compressible")
	}
	if !CompressibleContentType("application/x-custom", []string{"application/x-custom"}) {
		t.Fatal("operator extra mime type should be compressible")
	}
}
