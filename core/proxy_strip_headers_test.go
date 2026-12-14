package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// newRoundTripResponse builds a minimal response for transport tests.
func newRoundTripResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("ok")),
	}
}

func TestStripRequestHeadersTransport_DeletesCaseInsensitively(t *testing.T) {
	var seen http.Header
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen = req.Header.Clone()
		return newRoundTripResponse(), nil
	})

	transport := newStripRequestHeadersTransport(base, []string{"X-Forwarded-For", "X-Real-Ip"})

	req := httptest.NewRequest(http.MethodGet, "http://upstream.example.com/", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	req.Header.Set("x-real-ip", "203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Custom", "keep-me")

	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	defer res.Body.Close()

	if got := seen.Values("X-Forwarded-For"); len(got) != 0 {
		t.Fatalf("X-Forwarded-For should be removed, got %v", got)
	}
	if got := seen.Values("X-Real-IP"); len(got) != 0 {
		t.Fatalf("X-Real-IP should be removed, got %v", got)
	}
	if got := seen.Get("X-Custom"); got != "keep-me" {
		t.Fatalf("non-removed header must survive, got %q", got)
	}
	if got := seen.Get("X-Forwarded-Proto"); got != "https" {
		t.Fatalf("non-removed forwarding header must survive, got %q", got)
	}

	// The caller's request must not be mutated (RoundTripper contract).
	if got := req.Header.Get("X-Forwarded-For"); got == "" {
		t.Fatal("original request was mutated by the transport")
	}
}

type stubTransport struct{ called bool }

func (s *stubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s.called = true
	return newRoundTripResponse(), nil
}

func TestNewStripRequestHeadersTransport_EmptyListReturnsBase(t *testing.T) {
	base := &stubTransport{}
	if got := newStripRequestHeadersTransport(base, nil); got != http.RoundTripper(base) {
		t.Fatalf("expected the base transport when nothing is configured, got %T", got)
	}
	if base.called {
		t.Fatal("base transport must not be called while constructing the wrapper")
	}
	if got := newStripRequestHeadersTransport(nil, []string{"X-Forwarded-For"}); got == nil {
		t.Fatal("expected a transport when base is nil")
	}
}

func TestProxyStripHeaders_ContextRoundTrip(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://upstream.example.com/", nil)
	if got := proxyStripHeadersFromRequest(req); len(got) != 0 {
		t.Fatalf("expected no list without configuration, got %v", got)
	}

	wrapped := withProxyStripHeaders(req, []string{"X-Forwarded-For", "X-Real-IP"})
	got := proxyStripHeadersFromRequest(wrapped)
	if len(got) != 2 || got[0] != "X-Forwarded-For" || got[1] != "X-Real-IP" {
		t.Fatalf("unexpected list: %v", got)
	}

	// The list must not leak into the request that built the context.
	if v := req.Context().Value(proxyStripHeadersKey{}); v != nil {
		t.Fatalf("original request context was mutated: %v", v)
	}
}
