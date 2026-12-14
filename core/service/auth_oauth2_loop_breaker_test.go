package service

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gozooxoauth2 "github.com/go-zoox/oauth2"
	"github.com/go-zoox/zoox"
)

// navHeaders are the Fetch Metadata headers a modern browser sends for a
// top-level navigation (the only requests the loop breaker counts).
func navHeaders() map[string]string {
	return map[string]string{
		"Sec-Fetch-Dest": "document",
		"Sec-Fetch-Mode": "navigate",
		"Accept":         "text/html,application/xhtml+xml",
	}
}

// assetHeaders look like a browser fetching a page subresource.
func assetHeaders() map[string]string {
	return map[string]string{
		"Sec-Fetch-Dest": "image",
		"Sec-Fetch-Mode": "no-cors",
		"Accept":         "image/avif,image/webp,*/*",
	}
}

// serveOAuth2WithHeaders runs one request through ValidateOAuth2 with explicit
// request headers (navigation vs subresource behaviour).
func serveOAuth2WithHeaders(t *testing.T, svc *Service, target string, headers map[string]string, cookies ...*http.Cookie) (*httptest.ResponseRecorder, error) {
	t.Helper()

	app := zoox.New()
	app.Config.SecretKey = "test-secret"

	var handlerErr error
	app.Use(func(ctx *zoox.Context) {
		redirected, err := svc.ValidateOAuth2(ctx)
		if err != nil {
			handlerErr = err
			ctx.Status(http.StatusUnauthorized)
			return
		}
		if !redirected {
			ctx.String(http.StatusOK, "ok")
		}
	})

	req := httptest.NewRequest(http.MethodGet, target, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	for _, c := range cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec, handlerErr
}

func encodeBounceCookie(bounce oauth2Bounce) *http.Cookie {
	raw, _ := json.Marshal(bounce)
	return &http.Cookie{Name: oauth2BounceCookie, Value: base64.RawURLEncoding.EncodeToString(raw)}
}

func decodeBounceCookie(t *testing.T, c *http.Cookie) oauth2Bounce {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		t.Fatalf("decode bounce cookie %q: %v", c.Value, err)
	}
	var bounce oauth2Bounce
	if err := json.Unmarshal(raw, &bounce); err != nil {
		t.Fatalf("unmarshal bounce cookie: %v", err)
	}
	return bounce
}

// appendUniqueCookies merges response Set-Cookie values into a simulated cookie
// jar, keeping the newest value per cookie name (a browser keeps the last
// Set-Cookie for the same name and path).
func appendUniqueCookies(cookies []*http.Cookie, fresh ...*http.Cookie) []*http.Cookie {
	all := append(append([]*http.Cookie{}, cookies...), fresh...)
	seen := make(map[string]*http.Cookie, len(all))
	var order []string
	for _, c := range all {
		if _, ok := seen[c.Name]; !ok {
			order = append(order, c.Name)
		}
		seen[c.Name] = c
	}
	out := make([]*http.Cookie, 0, len(order))
	for _, name := range order {
		out = append(out, seen[name])
	}
	return out
}

// browserCookies drops deletion cookies (MaxAge < 0): a browser would not send
// them back.
func browserCookies(cookies []*http.Cookie) []*http.Cookie {
	out := make([]*http.Cookie, 0, len(cookies))
	for _, c := range cookies {
		if c.MaxAge < 0 {
			continue
		}
		out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
	}
	return out
}

// TestOAuth2LoopBreaker_RecoversOnFirstTripThenPages verifies the new two-phase
// behaviour: the first trip cleans the stale login state and redirects once
// (automatic recovery), and a second trip within the marker lifetime renders the
// recovery page instead of starting another login round.
func TestOAuth2LoopBreaker_RecoversOnFirstTripThenPages(t *testing.T) {
	svc := doreamonTestService("")
	svc.Auth.OAuth2.LoopBreaker.MaxRedirects = 3
	svc.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	var cookies []*http.Cookie
	for i := 0; i < 3; i++ {
		rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", browserCookies(cookies)...)
		if err != nil {
			t.Fatalf("redirect %d: unexpected error: %v", i+1, err)
		}
		if rec.Code != http.StatusFound {
			t.Fatalf("redirect %d: expected 302, got %d", i+1, rec.Code)
		}
		cookies = appendUniqueCookies(cookies, rec.Result().Cookies()...)
	}

	// 4th navigation: automatic recovery, not a dead-end page.
	rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", browserCookies(cookies)...)
	var loopErr *OAuth2LoopBreakerError
	if !errors.As(err, &loopErr) {
		t.Fatalf("expected *OAuth2LoopBreakerError on the first trip, got %T: %v", err, err)
	}
	if !loopErr.Recover {
		t.Fatal("the first trip must recover (redirect once) instead of rendering the page")
	}
	if loopErr.RecoveryURL != "/app" {
		t.Fatalf("expected recovery to return to the requested path, got %q", loopErr.RecoveryURL)
	}
	if got := GetOAuth2Metrics().LoopRecoveredTotal; got == 0 {
		t.Fatal("expected oauth2_loop_recovered_total to be incremented")
	}

	// Recovery side effects: the stale gateway session and flow are deleted, the
	// retry marker is set and the counter restarts so the retry gets a full budget.
	if c := findCookieForTest(rec, "gsession"); c == nil || c.MaxAge >= 0 {
		t.Fatalf("expected the gateway session cookie to be deleted during recovery, got %+v", c)
	}
	if c := findCookieForTest(rec, oauth2FlowCookie); c == nil || c.MaxAge >= 0 {
		t.Fatalf("expected the flow cookie to be deleted during recovery, got %+v", c)
	}
	trip := findCookieForTest(rec, oauth2LoopTripCookie)
	if trip == nil || trip.Value == "" {
		t.Fatal("expected the recovery marker cookie to be set")
	}
	bounceCookie := findCookieForTest(rec, oauth2BounceCookie)
	if bounceCookie == nil {
		t.Fatal("expected the bounce counter cookie to be rewritten")
	}
	if bounce := decodeBounceCookie(t, bounceCookie); bounce.Count != 0 {
		t.Fatalf("recovery must reset the counter for the retry, got count=%d", bounce.Count)
	}
	cookies = appendUniqueCookies(cookies, rec.Result().Cookies()...)

	// 5th request: the retry's callback fails again. The retry already happened, so
	// this must be the final recovery page instead of a third login round.
	rec, err = serveOAuth2(t, svc, http.MethodGet,
		"https://console.example.com/oauth2/callback?code=abc123&state=deadbeefdeadbeefdeadbeefdeadbeef",
		browserCookies(cookies)...)
	if err == nil || !errors.As(err, &loopErr) {
		t.Fatalf("expected the breaker to stop redirecting after a failed recovery, got %v", err)
	}
	if loopErr.Recover {
		t.Fatal("a second trip must render the page, not recover again")
	}
	if got := GetOAuth2Metrics().LoopBreakerTotal; got == 0 {
		t.Fatal("expected oauth2_loop_breaker_total to be incremented")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 notification status from the test app, got %d", rec.Code)
	}
}

// TestOAuth2LoopBreaker_SubresourceRequestsDoNotCount verifies that favicon,
// static assets and API/JSON requests never consume the breaker budget and
// never receive an OAuth redirect at all: a fetch/XHR hitting an unauthenticated
// ingress must be rejected as an API request instead of being bounced through
// the IdP (the bounce is what used to feed the endless authorize loop). The old
// v1.26.1 counter counted the favicon of the 401 page itself, so two retries
// tripped it.
func TestOAuth2LoopBreaker_SubresourceRequestsDoNotCount(t *testing.T) {
	svc := doreamonTestService("")
	svc.Auth.OAuth2.LoopBreaker.MaxRedirects = 2
	svc.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	var cookies []*http.Cookie
	targets := []struct {
		url     string
		headers map[string]string
	}{
		{"https://console.example.com/favicon.ico", assetHeaders()},
		{"https://console.example.com/assets/app.js", map[string]string{"Sec-Fetch-Dest": "script", "Accept": "*/*"}},
		{"https://console.example.com/api/data", map[string]string{"Accept": "application/json"}},
	}
	for i := 0; i < 3; i++ {
		for _, tc := range targets {
			rec, err := serveOAuth2WithHeaders(t, svc, tc.url, tc.headers, browserCookies(cookies)...)
			var apiErr *OAuth2APIUnauthorizedError
			if !errors.As(err, &apiErr) {
				t.Fatalf("subresource %s: expected an API unauthorized rejection, got err=%v rec=%d", tc.url, err, rec.Code)
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("subresource %s: expected 401, got %d", tc.url, rec.Code)
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("subresource %s: expected no Location header, got %q", tc.url, loc)
			}
			if set := rec.Header().Get("Set-Cookie"); set != "" {
				t.Fatalf("subresource %s: expected no Set-Cookie, got %q", tc.url, set)
			}
		}
	}

	// Two navigations are still allowed.
	for i := 0; i < 2; i++ {
		rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", browserCookies(cookies)...)
		if err != nil {
			t.Fatalf("navigation %d must be allowed, got %v", i+1, err)
		}
		cookies = appendUniqueCookies(cookies, rec.Result().Cookies()...)
	}

	// The third navigation trips the breaker and recovers.
	_, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", browserCookies(cookies)...)
	var loopErr *OAuth2LoopBreakerError
	if !errors.As(err, &loopErr) || !loopErr.Recover {
		t.Fatalf("expected the third navigation to recover, got %v", err)
	}
}

// TestOAuth2LoopBreaker_WindowExpiryResets verifies an expired window starts a
// fresh count instead of staying tripped forever.
func TestOAuth2LoopBreaker_WindowExpiryResets(t *testing.T) {
	svc := doreamonTestService("")
	svc.Auth.OAuth2.LoopBreaker.MaxRedirects = 2
	svc.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	expired := encodeBounceCookie(oauth2Bounce{Count: 5, FirstTS: time.Now().Add(-2 * time.Minute).Unix()})

	rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", expired)
	if err != nil {
		t.Fatalf("expired window must not be treated as tripped, got %v", err)
	}
	c := findCookieForTest(rec, oauth2BounceCookie)
	if c == nil {
		t.Fatal("expected a rewritten bounce cookie")
	}
	bounce := decodeBounceCookie(t, c)
	if bounce.Count != 1 {
		t.Fatalf("expired window must restart the count at 1, got %d", bounce.Count)
	}
	if age := time.Since(time.Unix(bounce.FirstTS, 0)); age > 5*time.Second {
		t.Fatalf("expired window must refresh first_ts, got age %s", age)
	}
}

// TestOAuth2LoopBreaker_ResetOnSuccessfulLogin verifies a completed login clears
// the counter and the recovery marker so an earlier abandoned attempt cannot trip
// the breaker later.
func TestOAuth2LoopBreaker_ResetOnSuccessfulLogin(t *testing.T) {
	app := zoox.New()
	app.Config.SecretKey = "test-secret"

	var clearedBounce, clearedTrip bool
	app.Use(func(ctx *zoox.Context) {
		ctx.Request.AddCookie(&http.Cookie{Name: oauth2BounceCookie, Value: "old"})
		ctx.Request.AddCookie(&http.Cookie{Name: oauth2LoopTripCookie, Value: "1"})
		completeOAuth2Login(ctx, "s1", "/", &gozooxoauth2.User{ID: "1", Username: "u"})
		for _, c := range ctx.Writer.Header().Values("Set-Cookie") {
			if strings.HasPrefix(c, oauth2BounceCookie+"=") && strings.Contains(c, "Max-Age=0") {
				clearedBounce = true
			}
			if strings.HasPrefix(c, oauth2LoopTripCookie+"=") && strings.Contains(c, "Max-Age=0") {
				clearedTrip = true
			}
		}
		ctx.String(http.StatusOK, "ok")
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://example.com/app", nil))
	if !clearedBounce {
		t.Fatal("successful login must clear the bounce counter cookie")
	}
	if !clearedTrip {
		t.Fatal("successful login must clear the recovery marker cookie")
	}
}

// TestOAuth2LoopBreaker_DisabledByConfig verifies the breaker can be disabled.
func TestOAuth2LoopBreaker_DisabledByConfig(t *testing.T) {
	disabled := false
	svc := doreamonTestService("")
	svc.Auth.OAuth2.LoopBreaker.Enabled = &disabled

	var cookies []*http.Cookie
	for i := 0; i < 10; i++ {
		rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", browserCookies(cookies)...)
		if err != nil {
			t.Fatalf("request %d: breaker disabled, unexpected error: %v", i+1, err)
		}
		if rec.Code != http.StatusFound {
			t.Fatalf("request %d: expected 302 with breaker disabled, got %d", i+1, rec.Code)
		}
		cookies = appendUniqueCookies(cookies, rec.Result().Cookies()...)
	}
}

// TestIsOAuth2BrowserNavigation documents the request classification.
func TestIsOAuth2BrowserNavigation(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		headers map[string]string
		path    string
		want    bool
	}{
		{"fetch metadata document", http.MethodGet, map[string]string{"Sec-Fetch-Dest": "document"}, "/app", true},
		{"fetch metadata navigate", http.MethodGet, map[string]string{"Sec-Fetch-Mode": "navigate"}, "/app", true},
		{"html accept fallback", http.MethodGet, map[string]string{"Accept": "text/html,application/xhtml+xml"}, "/app", true},
		{"json api", http.MethodGet, map[string]string{"Accept": "application/json"}, "/api/x", false},
		{"empty accept", http.MethodGet, nil, "/app", false},
		{"favicon", http.MethodGet, map[string]string{"Accept": "text/html"}, "/favicon.ico", false},
		{"asset suffix", http.MethodGet, map[string]string{"Accept": "text/html"}, "/assets/main.js", false},
		{"post navigation", http.MethodPost, map[string]string{"Sec-Fetch-Dest": "document"}, "/app", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "https://example.com"+tc.path, nil)
			for key, value := range tc.headers {
				req.Header.Set(key, value)
			}
			if got := isOAuth2BrowserNavigation(req); got != tc.want {
				t.Fatalf("isOAuth2BrowserNavigation(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
