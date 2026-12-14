package core

import (
	"context"
	"net/http"
)

// proxyStripHeadersKey carries the compiled request.headers_remove list on the
// outgoing request context. It rides on ctx.Request because zoox `ctx.Set` is a
// response-header alias, not a request store (same approach as proxyRunState).
type proxyStripHeadersKey struct{}

// withProxyStripHeaders attaches a copy of the compiled header-removal list to
// the request context so the outbound Transport can apply it.
func withProxyStripHeaders(req *http.Request, remove []string) *http.Request {
	if req == nil || len(remove) == 0 {
		return req
	}
	list := append([]string(nil), remove...)
	return req.WithContext(context.WithValue(req.Context(), proxyStripHeadersKey{}, list))
}

// proxyStripHeadersFromRequest returns the compiled header-removal list carried
// by the outgoing request, or nil when request.headers_remove is not configured.
func proxyStripHeadersFromRequest(req *http.Request) []string {
	if req == nil {
		return nil
	}
	remove, _ := req.Context().Value(proxyStripHeadersKey{}).([]string)
	return remove
}

// stripRequestHeadersTransport deletes configured request headers immediately
// before the request leaves ingress.
//
// go-zoox/proxy builds the outbound request in steps: clone the inbound request
// → Config.OnRequest (where request.headers is applied) → clean hop-by-hop
// headers → synthesise X-Real-IP / X-Forwarded-Proto|Host|Port|Target and
// handle X-Forwarded-For according to trust_proxy → clone the transport request.
// The Transport is therefore the only hook that runs after every synthesised
// header exists; deleting in OnRequest (or from the inbound request) cannot
// strip X-Forwarded-* / X-Real-IP because the proxy would re-add them.
type stripRequestHeadersTransport struct {
	base   http.RoundTripper
	remove []string
}

func newStripRequestHeadersTransport(base http.RoundTripper, remove []string) http.RoundTripper {
	if len(remove) == 0 {
		return base
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &stripRequestHeadersTransport{base: base, remove: remove}
}

func (t *stripRequestHeadersTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req != nil && len(t.remove) > 0 {
		// http.RoundTripper must not modify the caller's request; clone first.
		// Header.Del canonicalises the name, so matching is case-insensitive.
		out := req.Clone(req.Context())
		for _, name := range t.remove {
			out.Header.Del(name)
		}
		req = out
	}
	return t.base.RoundTrip(req)
}
