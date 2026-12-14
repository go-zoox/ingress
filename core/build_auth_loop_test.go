package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/service"
)

// browserNavigation builds a request that looks like a browser page load (the only
// requests the loop breaker counts) and attaches the given cookies.
func browserNavigation(target string, cookies []*http.Cookie) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	for _, cookie := range cookies {
		if cookie.MaxAge < 0 || cookie.Value == "" {
			continue // a browser would have deleted these
		}
		req.AddCookie(cookie)
	}
	return req
}

func newOAuth2LoopTestCore(t *testing.T, maxRedirects int) *core {
	t.Helper()

	cfg := buildOAuth2Config("oauth2.example.com", "doreamon")
	cfg.SecretKey = "test-secret" // stable per-process key so the session survives across requests
	cfg.Rules[0].Backend.Service.Auth.OAuth2.LoopBreaker.MaxRedirects = maxRedirects
	cfg.Rules[0].Backend.Service.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	return ins
}

// TestBuild_OAuth2_LoopBreaker_RecoversThenPages verifies the two-phase behaviour:
// after max_redirects the first trip cleans the stale login state and redirects
// once (automatic recovery); if the loop continues, the next trip answers with the
// explicit 401 + X-Ingress-Auth-Loop page instead of redirecting forever.
func TestBuild_OAuth2_LoopBreaker_RecoversThenPages(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 3)

	var cookies []*http.Cookie
	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/protected?tab=1", cookies))
		if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("redirect %d: expected 302/307, got %d", i+1, rec.Code)
		}
		cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)
	}

	// 4th navigation: automatic recovery.
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/protected?tab=1", cookies))
	if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("recovery must redirect once, got %d", rec.Code)
	}
	if got := rec.Header().Get("X-Ingress-Auth-Recover"); got != "1" {
		t.Fatalf("expected X-Ingress-Auth-Recover: 1, got %q", got)
	}
	if got := rec.Header().Get("Location"); got != "/protected?tab=1" {
		t.Fatalf("recovery must return to the requested path, got Location=%q", got)
	}
	if got := rec.Header().Get("X-Ingress-Auth-Loop"); got != "" {
		t.Fatalf("recovery must not be reported as a broken loop, got X-Ingress-Auth-Loop=%q", got)
	}
	if got := service.GetOAuth2Metrics().LoopRecoveredTotal; got == 0 {
		t.Fatal("expected oauth2_loop_recovered_total to be incremented")
	}
	cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)

	// 5th request: the retry's callback fails again. The recovery already ran, so
	// stop with the page instead of redirecting forever.
	rec = httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/oauth2/callback?code=abc123&state=badstate", cookies))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after the recovery also looped, got %d", rec.Code)
	}
	if rec.Header().Get("X-Ingress-Auth-Loop") != "1" {
		t.Fatalf("expected X-Ingress-Auth-Loop: 1, got %q", rec.Header().Get("X-Ingress-Auth-Loop"))
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Fatalf("a tripped breaker must not redirect, got Location=%q", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, "自动清理") {
		t.Fatalf("expected the recovery page copy in the body, got %q", body)
	}
	if got := service.GetOAuth2Metrics().LoopBreakerTotal; got == 0 {
		t.Fatal("expected oauth2_loop_breaker_total to be incremented")
	}
}

// TestBuild_OAuth2_Callback_MissingCode_RestartsLogin reproduces the reported
// dead-end: navigating directly to /oauth2/callback without code/state used to
// render a 401 page. It must restart the login instead.
func TestBuild_OAuth2_Callback_MissingCode_RestartsLogin(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 6)

	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/oauth2/callback", nil))

	if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected a redirect back to the provider, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.Contains(location, "authorize") || !strings.Contains(location, "state=") {
		t.Fatalf("expected the provider authorize URL, got %q", location)
	}
	if got := rec.Header().Get("X-Ingress-Auth-Loop"); got != "" {
		t.Fatalf("a single incomplete callback must not be reported as a loop, got %q", got)
	}
}

// TestBuild_OAuth2_LoopBreaker_SubresourceIgnored verifies a page load's
// subresources (favicon) cannot consume the breaker budget — the v1.26.1 bug that
// made the page appear after two refreshes.
func TestBuild_OAuth2_LoopBreaker_SubresourceIgnored(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 2)

	var cookies []*http.Cookie
	for i := 0; i < 6; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/favicon.ico", nil)
		req.Header.Set("Sec-Fetch-Dest", "image")
		req.Header.Set("Accept", "image/avif,image/webp,*/*")
		for _, cookie := range cookies {
			if cookie.MaxAge < 0 || cookie.Value == "" {
				continue
			}
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		ins.app.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("favicon %d: expected the API-style 401 (no OAuth redirect for subresources), got %d", i+1, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != "" {
			t.Fatalf("favicon %d: expected no redirect, got Location=%q", i+1, got)
		}
		if got := rec.Header().Get("Set-Cookie"); got != "" {
			t.Fatalf("favicon %d: expected no session cookie, got %q", i+1, got)
		}
		if body := rec.Body.String(); !strings.Contains(body, "authentication required") {
			t.Fatalf("favicon %d: expected the API unauthorized body, got %q", i+1, body)
		}
		cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)
	}

	// Two navigations are still allowed before the breaker recovers.
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/protected", cookies))
		if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("navigation %d must be allowed, got %d", i+1, rec.Code)
		}
		cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)
	}

	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/protected", cookies))
	if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("the first trip must recover with a redirect, got %d", rec.Code)
	}
	if got := rec.Header().Get("X-Ingress-Auth-Recover"); got != "1" {
		t.Fatalf("expected recovery after the third navigation, got X-Ingress-Auth-Recover=%q", got)
	}
}

// mergeSetCookies keeps the newest value per cookie name (the session cookie is
// re-issued on every response).
func mergeSetCookies(existing []*http.Cookie, added ...*http.Cookie) []*http.Cookie {
	for _, cookie := range added {
		replaced := false
		for i, old := range existing {
			if old.Name == cookie.Name {
				existing[i] = cookie
				replaced = true
				break
			}
		}
		if !replaced {
			existing = append(existing, cookie)
		}
	}
	return existing
}
