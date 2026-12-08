package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/service"
)

// TestBuild_OAuth2_LoopBreaker_Trips verifies that once a browser keeps bouncing
// through the login flow without ever completing the callback, ingress stops
// redirecting and answers with an explicit 401 + X-Ingress-Auth-Loop header.
func TestBuild_OAuth2_LoopBreaker_Trips(t *testing.T) {
	cfg := buildOAuth2Config("oauth2.example.com", "doreamon")
	cfg.SecretKey = "test-secret" // stable per-process key so the session survives across requests
	cfg.Rules[0].Backend.Service.Auth.OAuth2.LoopBreaker.MaxRedirects = 3
	cfg.Rules[0].Backend.Service.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	var cookies []*http.Cookie
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected", nil)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		ins.app.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("redirect %d: expected 302/307, got %d", i+1, rec.Code)
		}
		cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)
	}

	req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected", nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after the breaker trips, got %d", rec.Code)
	}
	if rec.Header().Get("X-Ingress-Auth-Loop") != "1" {
		t.Fatalf("expected X-Ingress-Auth-Loop: 1, got %q", rec.Header().Get("X-Ingress-Auth-Loop"))
	}
	if rec.Header().Get("Location") != "" {
		t.Fatalf("a tripped breaker must not redirect, got Location=%q", rec.Header().Get("Location"))
	}
	if body := rec.Body.String(); !strings.Contains(body, "熔断") {
		t.Fatalf("expected the loop-breaker page copy in the body, got %q", body)
	}
	if got := service.GetOAuth2Metrics().LoopBreakerTotal; got == 0 {
		t.Fatal("expected oauth2_loop_breaker_total to be incremented")
	}
}

// TestBuild_OAuth2_LoopBreaker_RetryEntryCountsAsBounce verifies the retry entry
// (/?_ingress_oauth2_retry=1) also goes through the breaker, so a loop cannot use
// the retry path to escape it.
func TestBuild_OAuth2_LoopBreaker_RetryEntryCountsAsBounce(t *testing.T) {
	cfg := buildOAuth2Config("oauth2.example.com", "doreamon")
	cfg.SecretKey = "test-secret" // stable per-process key so the session survives across requests
	cfg.Rules[0].Backend.Service.Auth.OAuth2.LoopBreaker.MaxRedirects = 1
	cfg.Rules[0].Backend.Service.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/?_ingress_oauth2_retry=1", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("first retry attempt: expected 302/307, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()

	req = httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/?_ingress_oauth2_retry=1", nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec = httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("second retry attempt must be refused by the breaker, got %d", rec.Code)
	}
	if rec.Header().Get("X-Ingress-Auth-Loop") != "1" {
		t.Fatalf("expected X-Ingress-Auth-Loop: 1, got %q", rec.Header().Get("X-Ingress-Auth-Loop"))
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
