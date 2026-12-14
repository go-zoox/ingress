package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/go-zoox/proxy"
	"github.com/go-zoox/zoox"
)

const (
	// proxyRetryMaxAttempts is the total number of upstream attempts for one
	// client request when the first attempt fails before a single byte reaches
	// the client. One retry mirrors nginx's proxy_next_upstream behavior.
	proxyRetryMaxAttempts = 2
	// proxyRetryDelay is a short pause before the retry so that an upstream that
	// just restarted (or a load-balancer endpoint that reset the connection) can
	// recover. Only paid by failing requests.
	proxyRetryDelay = 100 * time.Millisecond
	// proxyRetryMaxElapsed does not retry once the first attempt already spent
	// this long in the upstream stage: the client should see the error page
	// instead of waiting for a second slow attempt.
	proxyRetryMaxElapsed = 5 * time.Second
)

// proxyRunState records retry bookkeeping for a single client request. It is
// attached to the request context so both the access-log closures in build.go
// and the retry loop in ingressProxy observe the same attempt counter.
type proxyRunState struct {
	Attempt int
	LastErr error
}

type proxyRunStateKey struct{}

func withProxyRunState(req *http.Request, state *proxyRunState) *http.Request {
	if req == nil || state == nil {
		return req
	}
	return req.WithContext(context.WithValue(req.Context(), proxyRunStateKey{}, state))
}

// proxyAttemptFromContext returns the current upstream attempt (1-based) for
// access-log purposes.
func proxyAttemptFromContext(ctx *zoox.Context) int {
	if ctx == nil || ctx.Request == nil {
		return 1
	}
	state, ok := ctx.Request.Context().Value(proxyRunStateKey{}).(*proxyRunState)
	if !ok || state == nil || state.Attempt <= 0 {
		return 1
	}
	return state.Attempt
}

// serveUpstreamProxyWithRetry runs the upstream proxy for one request and
// retries a single time when the failure happened before the response started.
//
// go-zoox/proxy reports transport failures through Config.OnError, which
// core/build.go wires to render the ingress error page. Here the error is
// intercepted instead: a retryable failure leaves the response untouched, so a
// second attempt can still serve the client. On the final failure the original
// OnError handler renders the page and emits the access log line.
func (c *core) serveUpstreamProxyWithRetry(ctx *zoox.Context, cfg *proxy.Config) {
	innerOnError := cfg.OnError
	cfg.OnError = func(err error, _ http.ResponseWriter, _ *http.Request) {
		if err == nil {
			return
		}
		if state := proxyRunStateFromRequest(ctx); state != nil {
			state.LastErr = err
		}
	}

	state := proxyRunStateFromRequest(ctx)
	if state == nil {
		state = &proxyRunState{Attempt: 1}
	}

	attempts := proxyRetryMaxAttempts
	if !proxyRetryEligible(ctx.Request) {
		attempts = 1
	}

	upstream := proxy.New(cfg)
	// request.headers_remove is applied at the Transport boundary: it is the only
	// hook that runs after go-zoox/proxy synthesises X-Real-IP / X-Forwarded-*
	// from the inbound request (cf. request.headers, applied earlier in OnRequest).
	if remove := proxyStripHeadersFromRequest(ctx.Request); len(remove) > 0 {
		upstream.Transport = newStripRequestHeadersTransport(http.DefaultTransport, remove)
	}
	startedAt := time.Now()
	for attempt := 1; attempt <= attempts; attempt++ {
		state.Attempt = attempt
		state.LastErr = nil
		upstream.ServeHTTP(ctx.Writer, ctx.Request)

		err := state.LastErr
		if err == nil {
			if attempt > 1 {
				recordProxyRetrySuccess()
			}
			return
		}

		kind := proxyErrorKind(err)
		recordProxyUpstreamError(kind)

		if attempt < attempts &&
			!ctx.Writer.Written() &&
			ctx.Request.Context().Err() == nil &&
			time.Since(startedAt) < proxyRetryMaxElapsed &&
			proxyErrorRetryable(err) {
			recordProxyRetry(kind)
			ctx.Logger.Warnf(
				"[proxy] upstream error, retrying once (host=%s path=%s attempt=%d/%d kind=%s): %s",
				ctx.Hostname(), ctx.Path, attempt, attempts, kind, err,
			)
			if !sleepProxyRetry(ctx.Request.Context()) {
				return
			}
			continue
		}

		if innerOnError != nil {
			innerOnError(err, ctx.Writer, ctx.Request)
		}
		return
	}
}

func proxyRunStateFromRequest(ctx *zoox.Context) *proxyRunState {
	if ctx == nil || ctx.Request == nil {
		return nil
	}
	state, _ := ctx.Request.Context().Value(proxyRunStateKey{}).(*proxyRunState)
	return state
}

func sleepProxyRetry(ctx context.Context) bool {
	timer := time.NewTimer(proxyRetryDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// proxyRetryEligible limits retries to requests that are safe to repeat: a
// bodyless GET/HEAD (normal browser navigation, API read) that is not a
// protocol upgrade. Everything else (POST, PUT, WebSocket/CONNECT) can have
// side effects or a half-consumed body and is never retried.
func proxyRetryEligible(req *http.Request) bool {
	if req == nil {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead:
	default:
		return false
	}
	if req.ContentLength != 0 {
		return false
	}
	if req.Body != nil && req.Body != http.NoBody {
		return false
	}
	if isUpgradeRequest(req) {
		return false
	}
	return true
}

// isUpgradeRequest reports whether the client asked for a protocol upgrade
// (WebSocket, h2c, ...). Error pages must not be rendered for those.
func isUpgradeRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	if req.Header.Get("Upgrade") != "" {
		return true
	}
	for _, token := range strings.Split(req.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
			return true
		}
	}
	return false
}

// proxyErrorRetryable reports whether a transport failure is worth one retry.
//
// Retried: connection reset / refused / broken pipe / unexpected EOF, temporary
// DNS failures and other transient network errors. Not retried: deliberate
// proxy.HTTPError responses, timeouts (a second attempt would only make the
// client wait longer) and upgrade/protocol-switch failures (cannot be replayed).
func proxyErrorRetryable(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *proxy.HTTPError
	if errors.As(err, &httpErr) {
		return false
	}

	message := strings.ToLower(err.Error())
	if strings.Contains(message, "upgrade") || strings.Contains(message, "protocol switch") {
		return false
	}
	if proxyErrorIsTimeout(err) {
		return false
	}

	if errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsTemporary || dnsErr.IsTimeout
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		return !netErr.Timeout()
	}

	for _, fragment := range []string{"connection reset", "connection refused", "broken pipe", "unexpected eof", "eof"} {
		if strings.Contains(message, fragment) {
			return true
		}
	}
	return false
}

func proxyErrorIsTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "timeout")
}

// proxyErrorKind classifies an upstream failure for the access log
// (upstream_error=<kind>) and the proxy_upstream metrics counters.
func proxyErrorKind(err error) string {
	if err == nil {
		return ""
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsNotFound {
			return "dns_not_found"
		}
		return "dns_error"
	}

	message := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, syscall.ECONNRESET) || strings.Contains(message, "connection reset"):
		return "connection_reset"
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(message, "connection refused"):
		return "connection_refused"
	case errors.Is(err, syscall.EPIPE) || strings.Contains(message, "broken pipe"):
		return "broken_pipe"
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		strings.Contains(message, "unexpected eof") || strings.Contains(message, "eof"):
		return "eof"
	case proxyErrorIsTimeout(err):
		return "timeout"
	case strings.Contains(message, "tls:") || strings.Contains(message, "handshake"):
		return "tls_handshake"
	case strings.Contains(message, "upgrade") || strings.Contains(message, "protocol switch"):
		return "upgrade"
	default:
		return "other"
	}
}
