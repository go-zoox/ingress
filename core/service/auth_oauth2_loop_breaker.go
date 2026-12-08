package service

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-zoox/logger"
	"github.com/go-zoox/zoox"
)

const (
	// sessOAuth2Bounce counts authorize redirects for a browser session until a
	// callback completes. See OAuth2LoopBreaker.
	sessOAuth2Bounce = "ingress_oauth2_bounce"

	// OAuth2AuthLoopHeader is set to "1" on the 401 response produced when the
	// breaker trips. It is safe to expose publicly: it only says that this
	// gateway stopped redirecting, not why.
	OAuth2AuthLoopHeader = "X-Ingress-Auth-Loop"

	defaultOAuth2LoopMaxRedirects = 3
	defaultOAuth2LoopWindow       = 60 * time.Second
)

// OAuth2LoopBreakerError is returned by ValidateOAuth2 instead of redirecting
// when the session has already been sent to the provider too many times without
// completing a login. The caller must answer with a 401 error page (see
// OAuth2AuthLoopHeader) and must not redirect again.
type OAuth2LoopBreakerError struct {
	Count  int
	Window time.Duration
}

func (e *OAuth2LoopBreakerError) Error() string {
	return fmt.Sprintf("oauth2 authorization loop broken: %d redirects within %s without a completed login", e.Count, e.Window)
}

// oauth2Bounce is the small per-session counter persisted in the gateway session
// cookie: {count, first_ts}. It is intentionally tiny so it never contributes to
// the cookie-size failure it is meant to survive.
type oauth2Bounce struct {
	Count   int   `json:"count"`
	FirstTS int64 `json:"first_ts"`
}

// oauth2LoopBreakerSettings resolves the effective breaker configuration. Zero
// values mean "use the default" so a config file that omits the whole block, and
// code that constructs OAuth2Auth directly (tests), both get the safe defaults.
func oauth2LoopBreakerSettings(cfg *OAuth2Auth) (enabled bool, maxRedirects int, window time.Duration) {
	lb := cfg.LoopBreaker
	enabled = lb.Enabled == nil || *lb.Enabled
	maxRedirects = lb.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = defaultOAuth2LoopMaxRedirects
	}
	window = time.Duration(lb.WindowSeconds) * time.Second
	if window <= 0 {
		window = defaultOAuth2LoopWindow
	}
	return enabled, maxRedirects, window
}

// checkOAuth2LoopBreaker records one redirect attempt and reports whether the
// current request must be refused. It runs before any provider redirect is built
// so even the stale-state retry (state prefix "r1.") cannot loop: the breaker
// takes precedence over the retry, otherwise retries could be consumed as loop
// iterations and still loop.
func (s *Service) checkOAuth2LoopBreaker(ctx *zoox.Context, cfg *OAuth2Auth) error {
	enabled, maxRedirects, window := oauth2LoopBreakerSettings(cfg)
	if !enabled {
		return nil
	}

	now := time.Now()
	bounce := loadOAuth2Bounce(ctx)
	if bounce.FirstTS <= 0 || now.Sub(time.Unix(bounce.FirstTS, 0)) > window {
		// No record yet or the window expired: start a fresh window.
		bounce = oauth2Bounce{FirstTS: now.Unix()}
	}

	if bounce.Count >= maxRedirects {
		// Keep counting (bounded) so repeated blocked requests remain visible in
		// the session and the metrics keep reflecting reality.
		bounce.Count++
		saveOAuth2Bounce(ctx, bounce)
		recordOAuth2LoopBreaker()
		logger.Warnf("auth.oauth2.metric name=oauth2_loop_breaker_total value=1 host=%s path=%s count=%d window_seconds=%d",
			ctx.Host(), ctx.Path, bounce.Count, int(window.Seconds()))
		return &OAuth2LoopBreakerError{Count: bounce.Count, Window: window}
	}

	bounce.Count++
	saveOAuth2Bounce(ctx, bounce)
	enforceOAuth2SessionCookieBudget(ctx, cfg)
	return nil
}

// clearOAuth2LoopBreaker resets the counter. Called when a login finally
// completes (and when an authenticated session is observed), so a successful
// login is never punished by redirects from an earlier abandoned attempt.
func clearOAuth2LoopBreaker(ctx *zoox.Context) {
	if ctx.Session().Get(sessOAuth2Bounce) == "" {
		return
	}
	// Deleting only shrinks the session, so no budget check is needed here.
	ctx.Session().Del(sessOAuth2Bounce)
}

func loadOAuth2Bounce(ctx *zoox.Context) oauth2Bounce {
	raw := ctx.Session().Get(sessOAuth2Bounce)
	if raw == "" {
		return oauth2Bounce{}
	}
	var bounce oauth2Bounce
	if err := json.Unmarshal([]byte(raw), &bounce); err != nil {
		return oauth2Bounce{}
	}
	return bounce
}

func saveOAuth2Bounce(ctx *zoox.Context, bounce oauth2Bounce) {
	b, err := json.Marshal(bounce)
	if err != nil {
		return
	}
	ctx.Session().Set(sessOAuth2Bounce, string(b))
}
