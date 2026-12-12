package core

import (
	"bytes"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
	"github.com/klauspost/compress/zstd"
)

func compressionInt64Ptr(v int64) *int64            { return &v }
func compressionIntPtr(v int) *int                  { return &v }
func compressionExtensionsPtr(v []string) *[]string { return &v }

// compressionEnabled returns an explicitly enabled compression config with the
// lower size bound disabled, so small test payloads are still eligible.
func compressionEnabled(algorithms ...string) rule.Compression {
	cfg := rule.Compression{
		Enabled: trueValue(),
		MinSize: compressionInt64Ptr(0),
	}
	if len(algorithms) > 0 {
		cfg.Algorithms = algorithms
	}
	return cfg
}

func trueValue() *bool {
	v := true
	return &v
}

func compressionTestCore(t *testing.T, cfg *Config) *core {
	t.Helper()
	newCore, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins, ok := newCore.(*core)
	if !ok {
		t.Fatalf("expected *core, got %T", newCore)
	}
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	return ins
}

func compressionUpstreamEndpoint(t *testing.T, rawURL string) (string, int) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse upstream url: %v", err)
	}
	host, _, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("parse upstream host: %v", err)
	}
	port, err := strconv.ParseInt(u.Port(), 10, 64)
	if err != nil {
		t.Fatalf("parse upstream port: %v", err)
	}
	return host, int(port)
}

func compressionServiceConfig(host, upstreamURL string, compression rule.Compression, cache rule.BackendCache) *Config {
	var upstreamHost string
	var upstreamPort int64
	// reuse the same URL parsing without a *testing.T dependency
	if u, err := url.Parse(upstreamURL); err == nil {
		upstreamHost, _, _ = net.SplitHostPort(u.Host)
		upstreamPort, _ = strconv.ParseInt(u.Port(), 10, 64)
	}
	return &Config{
		Port:        8080,
		Compression: compression,
		Rules: []rule.Rule{
			{
				Host: host,
				Backend: rule.Backend{
					Service: service.Service{
						Name:     upstreamHost,
						Port:     upstreamPort,
						Protocol: "http",
					},
					Cache: cache,
				},
			},
		},
	}
}

func compressionGzipBytes(t *testing.T, src []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(src); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func compressionGunzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	return out
}

func compressionUnzstdBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatalf("zstd reader: %v", err)
	}
	defer zr.Close()
	out, err := zr.DecodeAll(data, nil)
	if err != nil {
		t.Fatalf("zstd decode: %v", err)
	}
	return out
}

func compressionUnbrotliBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	out, err := io.ReadAll(brotli.NewReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatalf("brotli read: %v", err)
	}
	return out
}

func compressionServed(ins *core, method, target, acceptEncoding string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	return rec
}

func compressionVaryAcceptEncoding(header http.Header) bool {
	for _, value := range header.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "Accept-Encoding") {
				return true
			}
		}
	}
	return false
}

func TestBuild_CompressionProxy_Gzip(t *testing.T) {
	body := []byte(strings.Repeat("body{color:#ffffff}", 300)) // ~5.7KB, compressible
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
	defer upstream.Close()

	cfg := compressionServiceConfig("compress.example.com", upstream.URL, compressionEnabled("gzip"), rule.BackendCache{})
	ins := compressionTestCore(t, cfg)

	rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "gzip, deflate", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("expected Content-Encoding gzip, got %q", got)
	}
	if !compressionVaryAcceptEncoding(rec.Header()) {
		t.Fatalf("expected Vary: Accept-Encoding, got %q", rec.Header().Values("Vary"))
	}
	if decoded := compressionGunzipBytes(t, rec.Body.Bytes()); !bytes.Equal(decoded, body) {
		t.Fatalf("decompressed body mismatch (len %d vs %d)", len(decoded), len(body))
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("expected Content-Length %d, got %q", rec.Body.Len(), cl)
	}
}

func TestBuild_CompressionProxy_UpstreamCompressedPassthrough(t *testing.T) {
	body := []byte(strings.Repeat("already-compressed-upstream-body", 120))
	compressed := compressionGzipBytes(t, body)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(compressed)))
		_, _ = w.Write(compressed)
	}))
	defer upstream.Close()

	cfg := compressionServiceConfig("compress.example.com", upstream.URL, compressionEnabled("gzip", "br"), rule.BackendCache{})
	ins := compressionTestCore(t, cfg)

	rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "gzip, br", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("expected upstream Content-Encoding gzip untouched, got %q", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), compressed) {
		t.Fatalf("expected upstream compressed bytes to pass through untouched")
	}
	if decoded := compressionGunzipBytes(t, rec.Body.Bytes()); !bytes.Equal(decoded, body) {
		t.Fatalf("single-decode body mismatch")
	}
}

func TestBuild_CompressionProxy_NegotiatesZstdOverGzip(t *testing.T) {
	body := []byte(strings.Repeat("zstd-preferred-static-content", 200))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(body)
	}))
	defer upstream.Close()

	cfg := compressionServiceConfig("compress.example.com", upstream.URL, compressionEnabled(), rule.BackendCache{})
	ins := compressionTestCore(t, cfg)

	rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "gzip, zstd", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "zstd" {
		t.Fatalf("expected zstd (server order breaks the q-value tie), got %q", got)
	}
	if decoded := compressionUnzstdBytes(t, rec.Body.Bytes()); !bytes.Equal(decoded, body) {
		t.Fatalf("zstd decoded body mismatch")
	}
}

func TestBuild_CompressionProxy_SkipsNonStaticAndSmall(t *testing.T) {
	largeBody := []byte(strings.Repeat("non-static-content", 200))
	smallBody := []byte("tiny")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/static/small.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = w.Write(smallBody)
		default:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(largeBody)
		}
	}))
	defer upstream.Close()

	cfg := compressionServiceConfig("compress.example.com", upstream.URL, rule.Compression{Enabled: trueValue()}, rule.BackendCache{})
	ins := compressionTestCore(t, cfg)

	t.Run("non static path", func(t *testing.T) {
		rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/api/data", "gzip", nil)
		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("expected no compression on /api/data, got %q", got)
		}
	})
	t.Run("below min size", func(t *testing.T) {
		rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/small.css", "gzip", nil)
		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("expected no compression below min_size, got %q", got)
		}
		if rec.Body.String() != string(smallBody) {
			t.Fatalf("expected identity body, got %q", rec.Body.String())
		}
	})
}

func TestBuild_CompressionProxy_PreferIdentityMode(t *testing.T) {
	body := []byte(strings.Repeat("prefer-identity-content", 200))
	upstreamSeen := make(chan string, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamSeen <- r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(body)
	}))
	defer upstream.Close()

	cases := []struct {
		name        string
		compression rule.Compression
		wantSeen    string
	}{
		{name: "passthrough keeps client header", compression: compressionEnabled("gzip"), wantSeen: "gzip, br"},
		{name: "prefer_identity pins upstream", compression: func() rule.Compression {
			c := compressionEnabled("gzip")
			c.UpstreamAcceptEncoding = "prefer_identity"
			return c
		}(), wantSeen: "identity"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := compressionServiceConfig("compress.example.com", upstream.URL, tc.compression, rule.BackendCache{})
			ins := compressionTestCore(t, cfg)
			rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "gzip, br", nil)
			if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
				t.Fatalf("expected gzip response, got %q", got)
			}
			if seen := <-upstreamSeen; seen != tc.wantSeen {
				t.Fatalf("upstream Accept-Encoding = %q, want %q", seen, tc.wantSeen)
			}
		})
	}
}

func TestBuild_CompressionProxy_SkipsRangeAndEventStream(t *testing.T) {
	body := []byte(strings.Repeat("range-or-sse-body", 100))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/static/range.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Header().Set("Content-Range", "bytes 0-3/1000")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(body[:4])
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write(body)
		}
	}))
	defer upstream.Close()

	cfg := compressionServiceConfig("compress.example.com", upstream.URL, compressionEnabled("gzip"), rule.BackendCache{})
	ins := compressionTestCore(t, cfg)

	rec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/range.css", "gzip", map[string]string{"Range": "bytes=0-3"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("expected 206 to stay uncompressed, got %q", got)
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 0-3/1000" {
		t.Fatalf("expected Content-Range preserved, got %q", got)
	}

	sse := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/events.css", "gzip", nil)
	if got := sse.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("expected text/event-stream to stay uncompressed, got %q", got)
	}
}

func TestBuild_CompressionHandler_FileServerGzip(t *testing.T) {
	dir := t.TempDir()
	body := []byte(strings.Repeat(".asset{display:block}", 300))
	if err := os.WriteFile(filepath.Join(dir, "style.css"), body, 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cfg := &Config{
		Port:        8080,
		Compression: compressionEnabled("gzip"),
		Rules: []rule.Rule{
			{
				Host: "handler.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:    handlerTypeFileServer,
						RootDir: dir,
					},
				},
			},
		},
	}
	ins := compressionTestCore(t, cfg)

	rec := compressionServed(ins, http.MethodGet, "http://handler.example.com/style.css", "gzip", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("expected gzip, got %q", got)
	}
	if !compressionVaryAcceptEncoding(rec.Header()) {
		t.Fatalf("expected Vary: Accept-Encoding")
	}
	if decoded := compressionGunzipBytes(t, rec.Body.Bytes()); !bytes.Equal(decoded, body) {
		t.Fatalf("decoded file_server body mismatch")
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("expected exact compressed Content-Length %d, got %q", rec.Body.Len(), cl)
	}
}

func TestBuild_CompressionHandler_FileServerRangeSkips(t *testing.T) {
	dir := t.TempDir()
	body := []byte(strings.Repeat("x", 4096))
	if err := os.WriteFile(filepath.Join(dir, "style.css"), body, 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cfg := &Config{
		Port:        8080,
		Compression: compressionEnabled("gzip"),
		Rules: []rule.Rule{
			{
				Host: "handler.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:    handlerTypeFileServer,
						RootDir: dir,
					},
				},
			},
		},
	}
	ins := compressionTestCore(t, cfg)

	// file_server does not implement partial content (pre-existing behavior), but
	// a Range request must still never be answered with a compressed body.
	rec := compressionServed(ins, http.MethodGet, "http://handler.example.com/style.css", "gzip", map[string]string{"Range": "bytes=0-99"})
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("expected Range request to stay uncompressed, got %q", got)
	}
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("expected full identity body for Range request, got status %d len %d", rec.Code, rec.Body.Len())
	}
}

func TestBuild_CompressionHandler_FileServerIndexCompressed(t *testing.T) {
	dir := t.TempDir()
	body := []byte("<html>" + strings.Repeat("<p>hello compression</p>", 200) + "</html>")
	if err := os.WriteFile(filepath.Join(dir, "index.html"), body, 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cfg := &Config{
		Port:        8080,
		Compression: compressionEnabled("gzip"),
		Rules: []rule.Rule{
			{
				Host: "handler.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:    handlerTypeFileServer,
						RootDir: dir,
					},
				},
			},
		},
	}
	ins := compressionTestCore(t, cfg)

	// The request path "/" has no static suffix, but file_server serves
	// index.html: the served file's extension is what gates compression.
	rec := compressionServed(ins, http.MethodGet, "http://handler.example.com/", "gzip", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("expected index.html served at / to be gzip, got %q", got)
	}
	if decoded := compressionGunzipBytes(t, rec.Body.Bytes()); !bytes.Equal(decoded, body) {
		t.Fatalf("decoded index.html body mismatch")
	}
}

func TestBuild_CompressionHandler_FileServerHeadSkips(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "style.css"), []byte(strings.Repeat("x", 4096)), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cfg := &Config{
		Port:        8080,
		Compression: compressionEnabled("gzip"),
		Rules: []rule.Rule{
			{
				Host: "handler.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:    handlerTypeFileServer,
						RootDir: dir,
					},
				},
			},
		},
	}
	ins := compressionTestCore(t, cfg)

	rec := compressionServed(ins, http.MethodHead, "http://handler.example.com/style.css", "gzip", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("expected HEAD to stay uncompressed, got %q", got)
	}
}

func TestBuild_CompressionHandler_FileServerCacheKeepsIdentity(t *testing.T) {
	dir := t.TempDir()
	body := []byte(strings.Repeat(".asset{color:#123456}", 300))
	if err := os.WriteFile(filepath.Join(dir, "style.css"), body, 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cfg := &Config{
		Port:        8080,
		Compression: compressionEnabled("gzip"),
		Rules: []rule.Rule{
			{
				Host: "handler.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:    handlerTypeFileServer,
						RootDir: dir,
					},
					Cache: rule.BackendCache{Enabled: true},
				},
			},
		},
	}
	ins := compressionTestCore(t, cfg)

	first := compressionServed(ins, http.MethodGet, "http://handler.example.com/style.css", "gzip", nil)
	if got := first.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("first request: expected gzip, got %q", got)
	}

	second := compressionServed(ins, http.MethodGet, "http://handler.example.com/style.css", "identity", nil)
	if got := second.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("cache hit for identity client must not be compressed, got %q", got)
	}
	if !bytes.Equal(second.Body.Bytes(), body) {
		t.Fatalf("cache hit returned non-identity body")
	}
	if got := second.Header().Get("X-Ingress-Cache"); got != "hit" {
		t.Fatalf("expected cache hit header, got %q", got)
	}
}

func TestBuild_CompressionServiceCacheHitCompressesPerClient(t *testing.T) {
	body := []byte(strings.Repeat(".cached{color:#654321}", 300))
	var upstreamCalls int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamCalls, 1)
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
	defer upstream.Close()

	cfg := compressionServiceConfig("compress.example.com", upstream.URL, compressionEnabled(), rule.BackendCache{Enabled: true})
	ins := compressionTestCore(t, cfg)

	gzipRec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "gzip", nil)
	if got := gzipRec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("first request: expected gzip, got %q", got)
	}
	if c := atomic.LoadInt32(&upstreamCalls); c != 1 {
		t.Fatalf("expected one upstream call, got %d", c)
	}

	brRec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "br", nil)
	if got := brRec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("cache hit: expected br for br client, got %q", got)
	}
	if decoded := compressionUnbrotliBytes(t, brRec.Body.Bytes()); !bytes.Equal(decoded, body) {
		t.Fatalf("cache hit br body mismatch")
	}
	if c := atomic.LoadInt32(&upstreamCalls); c != 1 {
		t.Fatalf("expected cache hit to avoid upstream, got %d calls", c)
	}

	identityRec := compressionServed(ins, http.MethodGet, "http://compress.example.com/static/app.css", "identity", nil)
	if got := identityRec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("cache hit identity: expected no coding, got %q", got)
	}
	if !bytes.Equal(identityRec.Body.Bytes(), body) {
		t.Fatalf("cache hit identity body mismatch")
	}
}
