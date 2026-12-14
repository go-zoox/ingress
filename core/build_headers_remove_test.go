package core

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
)

// newHeaderCaptureUpstream starts an upstream that records the request headers
// seen by the origin and replies with a small body.
func newHeaderCaptureUpstream(t *testing.T) (*httptest.Server, *http.Header) {
	t.Helper()
	seen := &http.Header{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)
	return upstream, seen
}

// proxyThroughIngress builds a core with one rule and serves a single request
// through it.
func proxyThroughIngress(t *testing.T, cfg *Config, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req.WithContext(context.Background()))
	return rec
}

func upstreamService(t *testing.T, upstream *httptest.Server, request service.Request) service.Service {
	t.Helper()
	host, portStr, err := net.SplitHostPort(upstream.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("Atoi: %v", err)
	}
	return service.Service{
		Name:     host,
		Port:     int64(port),
		Protocol: "http",
		Request:  request,
	}
}

func TestBuild_RequestHeadersRemove_StripsForwardingHeaders(t *testing.T) {
	upstream, seen := newHeaderCaptureUpstream(t)

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Service: upstreamService(t, upstream, service.Request{
						RemoveHeaders: []string{
							"X-Forwarded-For",
							"X-Real-IP",
							"True-Client-IP",
						},
					}),
				},
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/api/users", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	req.Header.Set("X-Real-IP", "203.0.113.9")
	req.Header.Set("True-Client-IP", "203.0.113.9")
	req.Header.Set("X-Custom", "keep-me")

	rec := proxyThroughIngress(t, cfg, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%q", rec.Code, rec.Body.String())
	}

	for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "True-Client-IP"} {
		if got := seen.Values(name); len(got) != 0 {
			t.Fatalf("%s must be removed before the upstream, got %v", name, got)
		}
	}
	if got := seen.Get("X-Custom"); got != "keep-me" {
		t.Fatalf("unrelated header must pass through, got %q", got)
	}
	// X-Forwarded-Proto/Host are not in the removal list, so they still reach the upstream.
	if got := seen.Get("X-Forwarded-Proto"); got == "" {
		t.Fatal("X-Forwarded-Proto should still be set when it is not removed")
	}
}

func TestBuild_RequestHeadersRemove_UnconfiguredKeepsProxyHeaders(t *testing.T) {
	upstream, seen := newHeaderCaptureUpstream(t)

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Service: upstreamService(t, upstream, service.Request{}),
				},
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")

	rec := proxyThroughIngress(t, cfg, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := seen.Get("X-Forwarded-For"); got == "" {
		t.Fatal("without headers_remove the proxy must still emit X-Forwarded-For")
	}
	if got := seen.Get("X-Real-IP"); got == "" {
		t.Fatal("without headers_remove the proxy must still emit X-Real-IP")
	}
}

func TestBuild_RequestHeadersRemove_PathLevel(t *testing.T) {
	upstream, seen := newHeaderCaptureUpstream(t)

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Service: upstreamService(t, upstream, service.Request{}),
				},
				Paths: []rule.Path{
					{
						Path: "^/internal/",
						Backend: rule.Backend{
							Service: upstreamService(t, upstream, service.Request{
								RemoveHeaders: []string{"x-forwarded-for"},
							}),
						},
					},
				},
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/internal/metrics", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")

	rec := proxyThroughIngress(t, cfg, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%q", rec.Code, rec.Body.String())
	}
	if got := seen.Values("X-Forwarded-For"); len(got) != 0 {
		t.Fatalf("path-level headers_remove must apply, got %v", got)
	}
}

func TestBuild_RequestHeadersRemove_ConflictIsRejected(t *testing.T) {
	upstream, _ := newHeaderCaptureUpstream(t)

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Service: upstreamService(t, upstream, service.Request{
						Headers:       map[string]string{"x-forwarded-for": "203.0.113.9"},
						RemoveHeaders: []string{"X-Forwarded-For"},
					}),
				},
			},
		},
	}

	_, err := New("test-version", cfg)
	if err == nil {
		t.Fatal("expected a prepare error for headers/headers_remove conflict")
	}
	if !strings.Contains(err.Error(), "header_remove") && !strings.Contains(err.Error(), "also appears in request.headers") {
		t.Fatalf("unexpected error: %v", err)
	}
}
