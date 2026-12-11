package service

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-zoox/logger"
	"github.com/go-zoox/zoox"
)

const (
	// sessOAuth2Bounce is the legacy v1.26.1 session key. It is no longer written
	// (the counter moved to its own cookie) but is still read once during a
	// rolling upgrade.
	sessOAuth2Bounce = "ingress_oauth2_bounce"

	// oauth2BounceCookie keeps the authorize-redirect counter in its own tiny
	// cookie (base64 JSON {count, first_ts}). Keeping it out of the gateway
	// session cookie is deliberate: recovery deletes that cookie, and the counter
	// must survive so a retry cannot escape the breaker.
	oauth2BounceCookie       = "ingress_oauth2_bounce"
	oauth2BounceCookieMaxAge = 600

	// oauth2LoopTripCookie marks that the breaker already cleaned the stale login
	// state and gave this browser one automatic retry. A second trip within its
	// lifetime renders the recovery page instead of starting another login round.
	oauth2LoopTripCookie       = "ingress_oauth2_loop_trip"
	oauth2LoopTripCookieMaxAge = 300

	// OAuth2AuthLoopHeader is set to "1" on the 401 response produced when the
	// breaker has to stop redirecting for good. It is safe to expose publicly: it
	// only says that this gateway stopped redirecting, not why.
	OAuth2AuthLoopHeader = "X-Ingress-Auth-Loop"

	// OAuth2AuthRecoverHeader is set to "1" on the 302 that performs the automatic
	// recovery (clean stale login state, retry once).
	OAuth2AuthRecoverHeader = "X-Ingress-Auth-Recover"

	// defaultOAuth2LoopMaxRedirects allows one healthy navigation plus a few
	// interrupted/retried navigations inside one window before the breaker acts.
	// Only top-level browser navigations are counted (see
	// isOAuth2BrowserNavigation), so ordinary subresource/API traffic cannot use
	// up the budget.
	defaultOAuth2LoopMaxRedirects = 6
	defaultOAuth2LoopWindow       = 60 * time.Second
)

// OAuth2LoopBreakerError is returned by ValidateOAuth2 when the browser has been
// sent to the provider too many times without completing a login.
//
// Two outcomes are possible, decided by Recover:
//   - Recover == true: the breaker has cleaned the unusable login state and the
//     caller must answer with a 302 to RecoveryURL (the automatic retry).
//   - Recover == false: the automatic retry already happened recently; the caller
//     must answer with the recovery page (401 + X-Ingress-Auth-Loop) and must not
//     redirect again.
type OAuth2LoopBreakerError struct {
	Count  int
	Window time.Duration
	// Recover reports that the caller should redirect to RecoveryURL once instead
	// of rendering the error page.
	Recover     bool
	RecoveryURL string
}

func (e *OAuth2LoopBreakerError) Error() string {
	if e.Recover {
		return fmt.Sprintf("oauth2 authorization loop detected after %d redirects within %s; automatic recovery started",
			e.Count, e.Window)
	}
	return fmt.Sprintf("oauth2 authorization loop broken: %d redirects within %s without a completed login", e.Count, e.Window)
}

// oauth2Bounce is the small counter persisted in its own cookie: {count, first_ts}.
// It is intentionally tiny so it never contributes to the cookie-size failure it
// is meant to survive.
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

// checkOAuth2LoopBreaker records one authorize redirect attempt and reports
// whether this request must be recovered/refused instead of redirected.
//
// Only top-level browser navigations are counted. Counting every request made the
// breaker fire on ordinary retries: a single 401 page load also fetches
// /favicon.ico, so the old limit of 3 tripped after two refreshes — exactly the
// "loop broken, clear your cookies" page users were seeing all the time.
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

	// Subresource/API requests never count and never trip: only a top-level
	// navigation can start another login round, so only a navigation loop is
	// worth breaking. (This is what kept the old breaker from firing on every
	// favicon/asset request of the page it had just rendered.)
	if !isOAuth2BrowserNavigation(ctx.Request) {
		return nil
	}

	bounce.Count++
	saveOAuth2Bounce(ctx, bounce)
	enforceOAuth2SessionCookieBudget(ctx, cfg)

	// maxRedirects is the number of login rounds a browser may still start; the
	// trip happens on the next one. With the default 6 a healthy login (one
	// redirect) never trips, while a tight / <-> /authorize <-> /callback loop is
	// caught in a few seconds.
	if bounce.Count <= maxRedirects {
		return nil
	}
	return s.tripOAuth2LoopBreaker(ctx, cfg, bounce, window)
}

// tripOAuth2LoopBreaker decides between the automatic recovery (first trip) and
// the final page (the recovery already happened within oauth2LoopTripCookieMaxAge).
func (s *Service) tripOAuth2LoopBreaker(ctx *zoox.Context, cfg *OAuth2Auth, bounce oauth2Bounce, window time.Duration) error {
	count := bounce.Count

	if hasOAuth2LoopTripCookie(ctx) {
		// Recovery already ran for this browser and the login still loops: stop.
		recordOAuth2LoopBreaker()
		logger.Warnf("auth.oauth2.metric name=oauth2_loop_breaker_total value=1 host=%s path=%s count=%d window_seconds=%d",
			ctx.Host(), ctx.Path, count, int(window.Seconds()))
		return &OAuth2LoopBreakerError{Count: count, Window: window}
	}

	// First trip: clean the unusable login state and retry once, instead of
	// dead-ending the user (or telling them to clear cookies by hand). Deleting
	// the gateway session cookie is the only way to guarantee a single small
	// Set-Cookie header, and it also self-heals the historic oversized/foreign-key
	// cookie failures.
	// The recovery redirect goes back to the page the browser wanted. For a callback
	// request the "page" is the callback itself, replaying it would be useless (and
	// would immediately be stale again), so recover to the site root instead.
	recoveryURL := sanitizeOAuth2FlowRedirect(ctx.Request.URL.RequestURI())
	if isOAuth2CallbackPath(ctx.Path, cfg) {
		recoveryURL = "/"
	}
	deleteOAuth2SessionCookie(ctx)
	clearOAuth2FlowCookie(ctx)
	setOAuth2LoopTripCookie(ctx)
	bounce.Count = 0
	saveOAuth2Bounce(ctx, bounce)

	recordOAuth2LoopRecovered()
	logger.Warnf("auth.oauth2.metric name=oauth2_loop_recovered_total value=1 host=%s path=%s count=%d window_seconds=%d",
		ctx.Host(), ctx.Path, count, int(window.Seconds()))
	return &OAuth2LoopBreakerError{Count: count, Window: window, Recover: true, RecoveryURL: recoveryURL}
}

// clearOAuth2LoopBreaker resets the counter and the recovery marker. Called when a
// login finally completes (and when an authenticated session is observed), so a
// successful login is never punished by redirects from an earlier abandoned attempt.
func clearOAuth2LoopBreaker(ctx *zoox.Context) {
	clearOAuth2BounceCookie(ctx)
	clearOAuth2LoopTripCookie(ctx)
	if ctx.Session().Get(sessOAuth2Bounce) != "" {
		// Only shrinking the session: no budget check is needed.
		ctx.Session().Del(sessOAuth2Bounce)
	}
}

func loadOAuth2Bounce(ctx *zoox.Context) oauth2Bounce {
	if c, err := ctx.Request.Cookie(oauth2BounceCookie); err == nil && strings.TrimSpace(c.Value) != "" {
		raw, err := base64.RawURLEncoding.DecodeString(c.Value)
		if err != nil {
			// Tolerate a padded value written by another implementation.
			raw, err = base64.URLEncoding.DecodeString(c.Value)
		}
		if err == nil {
			var bounce oauth2Bounce
			if json.Unmarshal(raw, &bounce) == nil {
				return bounce
			}
		}
	}

	// Rolling upgrade: v1.26.1 stored the counter in the gateway session.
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
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     oauth2BounceCookie,
		Value:    base64.RawURLEncoding.EncodeToString(b),
		Path:     "/",
		MaxAge:   oauth2BounceCookieMaxAge,
		HttpOnly: true,
		Secure:   requestScheme(ctx.Request) == "https",
		SameSite: http.SameSiteLaxMode,
	})
	if ctx.Session().Get(sessOAuth2Bounce) != "" {
		ctx.Session().Del(sessOAuth2Bounce)
	}
}

func clearOAuth2BounceCookie(ctx *zoox.Context) {
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     oauth2BounceCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   requestScheme(ctx.Request) == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func setOAuth2LoopTripCookie(ctx *zoox.Context) {
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     oauth2LoopTripCookie,
		Value:    "1",
		Path:     "/",
		MaxAge:   oauth2LoopTripCookieMaxAge,
		HttpOnly: true,
		Secure:   requestScheme(ctx.Request) == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func hasOAuth2LoopTripCookie(ctx *zoox.Context) bool {
	c, err := ctx.Request.Cookie(oauth2LoopTripCookie)
	return err == nil && c.Value != ""
}

func clearOAuth2LoopTripCookie(ctx *zoox.Context) {
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     oauth2LoopTripCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   requestScheme(ctx.Request) == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

// isOAuth2BrowserNavigation reports whether the request is a top-level browser
// navigation (the only kind of request that can loop through /authorize).
//
// Modern browsers send Fetch Metadata (Sec-Fetch-Dest: document for navigations);
// clients that do not are recognized by an HTML Accept header. Obvious static
// subresources (favicon, scripts, styles, images, API/JSON) are never counted.
func isOAuth2BrowserNavigation(req *http.Request) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}

	if dest := strings.TrimSpace(req.Header.Get("Sec-Fetch-Dest")); dest != "" {
		return strings.EqualFold(dest, "document")
	}
	if mode := strings.TrimSpace(req.Header.Get("Sec-Fetch-Mode")); mode != "" {
		return strings.EqualFold(mode, "navigate")
	}

	accept := strings.ToLower(req.Header.Get("Accept"))
	if !strings.Contains(accept, "text/html") {
		return false
	}
	if strings.Contains(accept, "application/json") {
		// A JSON/API client must never be counted, even when it links a browser
		// navigation Accept by accident.
		return false
	}
	return !isOAuth2StaticAssetPath(req.URL.Path)
}

// isOAuth2StaticAssetPath reports whether the path is a static subresource that a
// browser fetches automatically for a page. These requests must not consume the
// loop-breaker budget: the old counter let a single 401 page load (favicon!)
// count twice.
func isOAuth2StaticAssetPath(path string) bool {
	switch strings.ToLower(path) {
	case "/favicon.ico", "/robots.txt", "/manifest.json", "/manifest.webmanifest", "/site.webmanifest",
		"/apple-touch-icon.png", "/browserconfig.xml":
		return true
	}

	lower := strings.ToLower(path)
	if idx := strings.LastIndex(lower, "?"); idx >= 0 {
		lower = lower[:idx]
	}
	for _, suffix := range []string{
		".js", ".mjs", ".cjs", ".css", ".map",
		".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".avif", ".bmp",
		".woff", ".woff2", ".ttf", ".otf", ".eot",
		".mp4", ".webm", ".mp3", ".wav", ".ogg",
		".json", ".xml", ".txt", ".wasm",
	} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}
