package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
	"github.com/go-zoox/proxy"
)

type proxyTimeoutError struct{}

func (proxyTimeoutError) Error() string   { return "i/o timeout" }
func (proxyTimeoutError) Timeout() bool   { return true }
func (proxyTimeoutError) Temporary() bool { return true }

// zoox ctx.HTML sets Content-Type to exactly "text/html" (no charset
// parameter), so HTML error pages must be matched by prefix.
const errorPageHTMLContentType = "text/html"

func TestProxyRuntimeErrorStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, http.StatusBadGateway},
		{
			name: "dns name does not exist",
			err:  &net.DNSError{Err: "no such host", Name: "missing.invalid", IsNotFound: true},
			want: http.StatusNotFound,
		},
		{
			name: "dns transient failure",
			err:  &net.DNSError{Err: "server misbehaving", Name: "flaky.example", IsTemporary: true},
			want: http.StatusServiceUnavailable,
		},
		{
			name: "connection refused",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
			want: http.StatusServiceUnavailable,
		},
		{
			name: "connection refused (text only)",
			err:  errors.New("dial tcp 127.0.0.1:9: connect: connection refused"),
			want: http.StatusServiceUnavailable,
		},
		{
			name: "deadline exceeded",
			err:  context.DeadlineExceeded,
			want: http.StatusGatewayTimeout,
		},
		{
			name: "net timeout",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: proxyTimeoutError{}},
			want: http.StatusGatewayTimeout,
		},
		{
			name: "tls handshake failure",
			err:  errors.New("remote error: tls: handshake failure"),
			want: http.StatusBadGateway,
		},
		{
			name: "http error passthrough",
			err:  proxy.NewHTTPError(http.StatusNotFound, "Not Found"),
			want: http.StatusNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := proxyRuntimeErrorStatus(tc.err); got != tc.want {
				t.Fatalf("proxyRuntimeErrorStatus(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}

func proxyFailureConfig(host, serviceName string, port int64) *Config {
	return &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: host,
				Backend: rule.Backend{
					Type: backendTypeService,
					Service: service.Service{
						Protocol: "http",
						Name:     serviceName,
						Port:     port,
					},
				},
			},
		},
	}
}

func serveIngressRequest(ins *core, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	return rec
}

// A service name that does not exist is a routing miss: the client must get the
// 404 error page, not the 503 "service unavailable" page.
func TestBuild_UpstreamDNSNotFound_Renders404ErrorPage(t *testing.T) {
	cfg := proxyFailureConfig("missing.example.com", "nonexistent-ingress-dns-check.invalid", 80)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodGet, "http://missing.example.com/some/path", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for a service name that does not exist, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, errorPageHTMLContentType) {
		t.Fatalf("expected HTML error page, got Content-Type %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("expected a rendered error page, got body %q", body)
	}
	if !strings.Contains(body, "404") {
		t.Fatalf("expected the 404 page, got body %q", body)
	}
	// Internal resolver details must stay hidden unless error_page_expose_details is on.
	if strings.Contains(body, "nonexistent-ingress-dns-check.invalid") {
		t.Fatalf("error page leaked internal service name: %q", body)
	}
}

// When the upstream exists but nothing is listening (container restarting, host
// down), the client must get the 503 error page instead of go-zoox/proxy's bare
// text "Service Unavailable".
func TestBuild_UpstreamConnectionRefused_Renders503ErrorPage(t *testing.T) {
	cfg := proxyFailureConfig("down.example.com", "127.0.0.1", 1)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodGet, "http://down.example.com/api/x", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when the upstream refuses connections, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, errorPageHTMLContentType) {
		t.Fatalf("expected HTML error page, got Content-Type %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("expected a rendered error page, got body %q", body)
	}
	if !strings.Contains(body, "Service Unavailable") {
		t.Fatalf("expected the 503 page copy, got body %q", body)
	}
	// The bare text body used to be exactly "Service Unavailable".
	if strings.TrimSpace(body) == "Service Unavailable" {
		t.Fatalf("still serving the plain text body")
	}
}

// A protocol upgrade (WebSocket) whose upstream cannot be reached must answer
// with a real HTTP error. Skipping the error page for upgrade requests used to
// leave the client with an empty 200 response.
func TestBuild_UpgradeRequestUpstreamFailure_Renders503ErrorPage(t *testing.T) {
	cfg := proxyFailureConfig("ws-down.example.com", "127.0.0.1", 1)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodGet, "http://ws-down.example.com/socket", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for an upgrade request with a dead upstream, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, errorPageHTMLContentType) {
		t.Fatalf("expected HTML error page, got Content-Type %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "<!DOCTYPE html>") {
		t.Fatalf("expected a rendered error page, got body %q", rec.Body.String())
	}
}

// API clients asking for JSON keep getting JSON, but now through the same
// error page pipeline (status/message envelope instead of raw text).
func TestBuild_UpstreamConnectionRefused_JSONNegotiated(t *testing.T) {
	cfg := proxyFailureConfig("down.example.com", "127.0.0.1", 1)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodGet, "http://down.example.com/api/x", nil)
	req.Header.Set("Accept", "application/json")
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, errorPageContentTypeJSON) {
		t.Fatalf("expected JSON error body, got Content-Type %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"status":503`) {
		t.Fatalf("expected a JSON error envelope with status 503, got %q", body)
	}
}

// Upstream responses are passed through untouched: an origin that answers 503
// itself (e.g. its own maintenance page) must not be rewritten into the ingress
// error page.
func TestBuild_UpstreamOwn503_PassedThroughUnchanged(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("origin maintenance window"))
	}))
	defer upstream.Close()

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))
	if err != nil {
		t.Fatalf("split upstream address: %v", err)
	}
	var port int64
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		t.Fatalf("parse upstream port: %v", err)
	}
	if host == "" {
		host = "127.0.0.1"
	}

	cfg := proxyFailureConfig("origin-down.example.com", host, port)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodGet, "http://origin-down.example.com/api/health", nil)
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected the origin status to be proxied, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "origin maintenance window" {
		t.Fatalf("origin body must be passed through unchanged, got %q", body)
	}
}

// Client-side cancellations (SSE disconnect, aborted navigation) must not be
// reported as upstream failures nor rendered as an error page.
func TestProxyErrorIgnorable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"canceled", context.Canceled, true},
		{"wrapped canceled", fmt.Errorf("proxy: %w", context.Canceled), true},
		{"deadline exceeded", context.DeadlineExceeded, false},
		{"connection refused", errors.New("dial tcp 127.0.0.1:9: connect: connection refused"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := proxyErrorIgnorable(tc.err); got != tc.want {
				t.Fatalf("proxyErrorIgnorable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
