package core

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/go-zoox/proxy"
)

// startResetThenOKUpstream accepts connections and resets the first
// resetFirst ones (SO_LINGER 0 => TCP RST, the "read: connection reset by peer"
// failure seen through an unstable load balancer/tunnel). Later connections are
// answered with a 200 so a retried request can succeed.
func startResetThenOKUpstream(t *testing.T, resetFirst int) (host string, port int64, accepts *int32) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var count int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			attempt := atomic.AddInt32(&count, 1)
			if int(attempt) <= resetFirst {
				if tcpConn, ok := conn.(*net.TCPConn); ok {
					_ = tcpConn.SetLinger(0)
				}
				_ = conn.Close()
				continue
			}
			go func(c net.Conn) {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, req.Body)
				body := "ok-after-retry"
				_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
			}(conn)
		}
	}()

	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split listen address: %v", err)
	}
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		t.Fatalf("parse listen port: %v", err)
	}
	return host, port, &count
}

func TestProxyErrorKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"dns not found", &net.DNSError{Err: "no such host", Name: "missing.invalid", IsNotFound: true}, "dns_not_found"},
		{"dns transient", &net.DNSError{Err: "server misbehaving", Name: "flaky.example", IsTemporary: true}, "dns_error"},
		{"connection reset", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, "connection_reset"},
		{"connection reset text", errors.New("read tcp 172.19.0.9:1->172.19.0.1:30201: read: connection reset by peer"), "connection_reset"},
		{"connection refused", errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), "connection_refused"},
		{"broken pipe", errors.New("write tcp 127.0.0.1:1->127.0.0.1:2: write: broken pipe"), "broken_pipe"},
		{"unexpected eof", io.ErrUnexpectedEOF, "eof"},
		{"deadline", context.DeadlineExceeded, "timeout"},
		{"tls", errors.New("remote error: tls: handshake failure"), "tls_handshake"},
		{"upgrade", errors.New("upgrade request failed"), "upgrade"},
		{"other", errors.New("some dial failure"), "other"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := proxyErrorKind(tc.err); got != tc.want {
				t.Fatalf("proxyErrorKind(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestProxyErrorRetryable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"connection reset", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, true},
		{"connection reset text", errors.New("read: connection reset by peer"), true},
		{"connection refused", errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), true},
		{"unexpected eof", io.ErrUnexpectedEOF, true},
		{"temporary dns", &net.DNSError{Err: "server misbehaving", Name: "flaky.example", IsTemporary: true}, true},
		{"dns not found", &net.DNSError{Err: "no such host", Name: "missing.invalid", IsNotFound: true}, false},
		{"timeout", context.DeadlineExceeded, false},
		{"io timeout text", errors.New("read tcp: i/o timeout"), false},
		{"http error", proxy.NewHTTPError(http.StatusNotFound, "Not Found"), false},
		{"upgrade", errors.New("unexpected protocol switch"), false},
		{"other", errors.New("some dial failure"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := proxyErrorRetryable(tc.err); got != tc.want {
				t.Fatalf("proxyErrorRetryable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestProxyRetryEligible(t *testing.T) {
	newReq := func(method, target string, body io.Reader) *http.Request {
		return httptest.NewRequest(method, target, body)
	}

	cases := []struct {
		name string
		req  *http.Request
		want bool
	}{
		{"get", newReq(http.MethodGet, "http://example.com/", nil), true},
		{"head", newReq(http.MethodHead, "http://example.com/", nil), true},
		{"post", newReq(http.MethodPost, "http://example.com/", strings.NewReader("x")), false},
		{"get with body", newReq(http.MethodGet, "http://example.com/", strings.NewReader("x")), false},
		{"websocket upgrade", func() *http.Request {
			req := newReq(http.MethodGet, "http://example.com/ws", nil)
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Connection", "Upgrade")
			return req
		}(), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := proxyRetryEligible(tc.req); got != tc.want {
				t.Fatalf("proxyRetryEligible = %v, want %v", got, tc.want)
			}
		})
	}
}

// A connection reset before a single byte reaches the client is retried once,
// so the browser navigation succeeds instead of showing an error page.
func TestBuild_UpstreamConnectionReset_RetriesOnceAndSucceeds(t *testing.T) {
	host, port, accepts := startResetThenOKUpstream(t, 1)
	cfg := proxyFailureConfig("reset.example.com", host, port)
	ins := mustBuildIngressCore(t, cfg)

	before := GetProxyMetrics()

	req := httptest.NewRequest(http.MethodGet, "http://reset.example.com/api/retry", nil)
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected the retried request to succeed, got %d (%s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "ok-after-retry" {
		t.Fatalf("expected the retried response body, got %q", body)
	}
	if got := atomic.LoadInt32(accepts); got != 2 {
		t.Fatalf("expected exactly 2 upstream attempts, got %d", got)
	}

	after := GetProxyMetrics()
	if after.UpstreamRetryTotal <= before.UpstreamRetryTotal {
		t.Fatalf("expected upstream_retry_total to increase, got %d -> %d", before.UpstreamRetryTotal, after.UpstreamRetryTotal)
	}
	if after.UpstreamRetrySuccessTotal <= before.UpstreamRetrySuccessTotal {
		t.Fatalf("expected upstream_retry_success_total to increase, got %d -> %d", before.UpstreamRetrySuccessTotal, after.UpstreamRetrySuccessTotal)
	}
	if after.ConnectionResetTotal <= before.ConnectionResetTotal {
		t.Fatalf("expected upstream_connection_reset_total to increase, got %d -> %d", before.ConnectionResetTotal, after.ConnectionResetTotal)
	}
}

// A persistent connection reset is attempted exactly twice (one retry) and then
// the client gets the 502 error page - never go-zoox/proxy's bare text body.
func TestBuild_UpstreamConnectionReset_RetriesOnceThenRenders502(t *testing.T) {
	host, port, accepts := startResetThenOKUpstream(t, 1<<30)
	cfg := proxyFailureConfig("reset.example.com", host, port)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodGet, "http://reset.example.com/api/retry", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 after a reset on both attempts, got %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, errorPageHTMLContentType) {
		t.Fatalf("expected HTML error page, got Content-Type %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("expected a rendered 502 error page, got body %q", body)
	}
	if strings.TrimSpace(body) == "read: connection reset by peer" {
		t.Fatalf("still serving the bare upstream error text")
	}
	if got := atomic.LoadInt32(accepts); got != 2 {
		t.Fatalf("expected 2 upstream attempts (initial + one retry), got %d", got)
	}
}

// Non-idempotent requests are never retried: the client may already have caused
// a side effect upstream.
func TestBuild_UpstreamConnectionReset_PostIsNotRetried(t *testing.T) {
	host, port, accepts := startResetThenOKUpstream(t, 1<<30)
	cfg := proxyFailureConfig("reset.example.com", host, port)
	ins := mustBuildIngressCore(t, cfg)

	req := httptest.NewRequest(http.MethodPost, "http://reset.example.com/api/create", strings.NewReader(`{"a":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := serveIngressRequest(ins, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for a failed POST, got %d (%s)", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(accepts); got != 1 {
		t.Fatalf("expected exactly 1 upstream attempt for POST, got %d", got)
	}
}

// The access log exposes the retry attempt and the failure kind only when they
// are meaningful, keeping the historical line shape for healthy requests.
func TestAccessLog_UpstreamRetryFields(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)

	plain := buildAccessLogExtraFields(req, accessLogMeta{UpstreamStatus: http.StatusOK})
	if strings.Contains(plain, "upstream_attempt=") || strings.Contains(plain, "upstream_error=") {
		t.Fatalf("healthy access log line must not carry retry fields: %q", plain)
	}

	retried := buildAccessLogExtraFields(req, accessLogMeta{
		UpstreamStatus:  http.StatusOK,
		UpstreamAttempt: 2,
	})
	if !strings.Contains(retried, " upstream_attempt=2") {
		t.Fatalf("expected upstream_attempt=2 in %q", retried)
	}

	failed := buildAccessLogExtraFields(req, accessLogMeta{
		UpstreamStatus:  http.StatusBadGateway,
		UpstreamAttempt: 2,
		UpstreamError:   "connection_reset",
	})
	if !strings.Contains(failed, " upstream_attempt=2") || !strings.Contains(failed, " upstream_error=connection_reset") {
		t.Fatalf("expected upstream_attempt/upstream_error in %q", failed)
	}
}
