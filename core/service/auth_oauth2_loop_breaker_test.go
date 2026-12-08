package service

import (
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

// TestOAuth2LoopBreaker_TripsAfterThreshold verifies the core breaker behaviour:
// the configured number of authorize redirects is allowed, and the next request
// is refused instead of redirecting again.
func TestOAuth2LoopBreaker_TripsAfterThreshold(t *testing.T) {
	svc := doreamonTestService("https://idp.example.com/oauth2/callback")
	svc.Auth.OAuth2.LoopBreaker.MaxRedirects = 3
	svc.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	var cookies []*http.Cookie
	for i := 0; i < 3; i++ {
		rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", cookies...)
		if err != nil {
			t.Fatalf("redirect %d: unexpected error: %v", i+1, err)
		}
		if rec.Code != http.StatusFound {
			t.Fatalf("redirect %d: expected 302, got %d", i+1, rec.Code)
		}
		if loc := rec.Header().Get("Location"); !strings.Contains(loc, "authorize") {
			t.Fatalf("redirect %d: expected provider authorize URL, got %q", i+1, loc)
		}
		cookies = appendUniqueCookies(cookies, rec.Result().Cookies()...)
	}

	rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", cookies...)
	if err == nil {
		t.Fatalf("expected the loop breaker to refuse the 4th redirect, got %d %q", rec.Code, rec.Header().Get("Location"))
	}
	var loopErr *OAuth2LoopBreakerError
	if !errors.As(err, &loopErr) {
		t.Fatalf("expected *OAuth2LoopBreakerError, got %T: %v", err, err)
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	if rec.Header().Get("Location") != "" {
		t.Fatalf("a tripped breaker must not redirect, got Location=%q", rec.Header().Get("Location"))
	}
	if got := GetOAuth2Metrics().LoopBreakerTotal; got == 0 {
		t.Fatal("expected oauth2_loop_breaker_total to be incremented")
	}

	// The breaker stays tripped while the window is open: a 5th request is still
	// refused (and does not redirect).
	if _, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", cookies...); err == nil {
		t.Fatal("expected subsequent requests to stay refused while the breaker is tripped")
	}
}

// TestOAuth2LoopBreaker_WindowExpiryResets verifies an expired window starts a
// fresh count instead of staying tripped forever.
func TestOAuth2LoopBreaker_WindowExpiryResets(t *testing.T) {
	svc := doreamonTestService("https://idp.example.com/oauth2/callback")
	svc.Auth.OAuth2.LoopBreaker.MaxRedirects = 1
	svc.Auth.OAuth2.LoopBreaker.WindowSeconds = 60

	// Seed a tripped record whose window started well in the past.
	expired, _ := json.Marshal(oauth2Bounce{Count: 5, FirstTS: time.Now().Add(-2 * time.Minute).Unix()})

	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	var err error
	var stored oauth2Bounce
	app.Use(func(ctx *zoox.Context) {
		ctx.Session().Set(sessOAuth2Bounce, string(expired))
		err = svc.checkOAuth2LoopBreaker(ctx, &svc.Auth.OAuth2)
		raw := ctx.Session().Get(sessOAuth2Bounce)
		_ = json.Unmarshal([]byte(raw), &stored)
		ctx.String(http.StatusOK, "ok")
	})

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	if err != nil {
		t.Fatalf("expired window must not be treated as tripped, got %v", err)
	}
	if stored.Count != 1 {
		t.Fatalf("expired window must restart the count at 1, got %d", stored.Count)
	}
	if age := time.Since(time.Unix(stored.FirstTS, 0)); age > 5*time.Second {
		t.Fatalf("expired window must refresh first_ts, got age %s", age)
	}
}

// TestOAuth2LoopBreaker_ResetOnSuccessfulLogin verifies a completed login clears
// the counter so an earlier abandoned attempt cannot trip the breaker later.
func TestOAuth2LoopBreaker_ResetOnSuccessfulLogin(t *testing.T) {
	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	var remaining string
	app.Use(func(ctx *zoox.Context) {
		b, _ := json.Marshal(oauth2Bounce{Count: 2, FirstTS: time.Now().Unix()})
		ctx.Session().Set(sessOAuth2Bounce, string(b))
		completeOAuth2Login(ctx, "s1", "/", &gozooxoauth2.User{ID: "1", Username: "u"})
		remaining = ctx.Session().Get(sessOAuth2Bounce)
		ctx.String(http.StatusOK, "ok")
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://example.com/app", nil))
	if remaining != "" {
		t.Fatalf("successful login must clear the bounce counter, got %q", remaining)
	}
}

func TestOAuth2LoopBreaker_DisabledByConfig(t *testing.T) {
	disabled := false
	svc := doreamonTestService("https://idp.example.com/oauth2/callback")
	svc.Auth.OAuth2.LoopBreaker.Enabled = &disabled

	var cookies []*http.Cookie
	for i := 0; i < 10; i++ {
		rec, err := serveOAuth2(t, svc, http.MethodGet, "https://console.example.com/app", cookies...)
		if err != nil {
			t.Fatalf("request %d: breaker disabled, unexpected error: %v", i+1, err)
		}
		if rec.Code != http.StatusFound {
			t.Fatalf("request %d: expected 302 with breaker disabled, got %d", i+1, rec.Code)
		}
		cookies = appendUniqueCookies(cookies, rec.Result().Cookies()...)
	}
}

// appendUniqueCookies adds cookies, keeping the newest value for duplicate names
// (session cookies are re-issued on every redirect).
func appendUniqueCookies(existing []*http.Cookie, added ...*http.Cookie) []*http.Cookie {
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
