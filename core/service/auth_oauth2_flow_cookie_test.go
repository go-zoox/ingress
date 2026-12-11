package service

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-zoox/zoox"
)

// flowCookieFromRec returns the ingress_oauth2_flow Set-Cookie from a response.
func flowCookieFromRec(rec *httptest.ResponseRecorder) *http.Cookie {
	cookie := findCookieForTest(rec, oauth2FlowCookie)
	if cookie == nil || cookie.MaxAge < 0 {
		return nil
	}
	return cookie
}

// TestOAuth2FlowCookie_RoundTrip verifies the state -> originalURL map survives
// in its own cookie: write on the redirect, read on the callback.
func TestOAuth2FlowCookie_RoundTrip(t *testing.T) {
	cfg := &OAuth2Auth{}
	var wrote, peek, consumed string
	var found, foundAfterTake, cookieCleared bool

	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	app.Use(func(ctx *zoox.Context) {
		saveOAuth2FlowFor(ctx, cfg, "state1", "/deep/link?tab=2")
		wrote = ctx.Session().Get(sessOAuth2Flows)
		ctx.String(http.StatusOK, "ok")
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("save: expected 200, got %d", rec.Code)
	}
	if wrote != "" {
		t.Fatalf("with flow_cookie enabled the session must not carry flows, got %q", wrote)
	}
	flowCookie := flowCookieFromRec(rec)
	if flowCookie == nil {
		t.Fatal("expected an ingress_oauth2_flow Set-Cookie")
	}
	if flowCookie.HttpOnly == false {
		t.Fatal("flow cookie must be HttpOnly")
	}
	if flowCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("flow cookie SameSite = %v, want Lax", flowCookie.SameSite)
	}
	if flowCookie.MaxAge <= 0 || flowCookie.MaxAge > 300 {
		t.Fatalf("flow cookie MaxAge = %d, want 1..300", flowCookie.MaxAge)
	}

	// Callback request: the flow cookie alone must resolve the redirect.
	app2 := zoox.New()
	app2.Config.SecretKey = "test-secret"
	app2.Use(func(ctx *zoox.Context) {
		peek, found = lookupOAuth2Flow(ctx, "state1")
		consumed, foundAfterTake = takeOAuth2Flow(ctx, "state1")
		ctx.String(http.StatusOK, "ok")
	})
	req := httptest.NewRequest(http.MethodGet, "https://console.example.com/oauth2/callback?code=c&state=state1", nil)
	req.AddCookie(flowCookie)
	rec2 := httptest.NewRecorder()
	app2.ServeHTTP(rec2, req)

	if !found || peek != "/deep/link?tab=2" {
		t.Fatalf("lookup from flow cookie = %q, found=%v", peek, found)
	}
	if !foundAfterTake || consumed != "/deep/link?tab=2" {
		t.Fatalf("take from flow cookie = %q, ok=%v", consumed, foundAfterTake)
	}
	cookieCleared = flowCookieFromRec(rec2) == nil
	if !cookieCleared {
		t.Fatal("consuming the last flow must clear the flow cookie")
	}
}

// base64FlowCookie encodes a raw JSON flow list the way the flow cookie is written.
func base64FlowCookie(t *testing.T, jsonFlows string) string {
	t.Helper()
	return base64.RawURLEncoding.EncodeToString([]byte(jsonFlows))
}

// TestOAuth2FlowCookie_PrunesToMaxEntries verifies the flow cookie is bounded to
// 8 in-flight logins, keeping the newest ones.
func TestOAuth2FlowCookie_PrunesToMaxEntries(t *testing.T) {
	cfg := &OAuth2Auth{}
	var flows int
	var newest, oldest string

	// Each login redirect is its own request: carry the flow cookie forward.
	var cookie *http.Cookie
	for i := 0; i < 10; i++ {
		app := zoox.New()
		app.Config.SecretKey = "test-secret"
		i := i
		app.Use(func(ctx *zoox.Context) {
			saveOAuth2FlowFor(ctx, cfg, uniqueStateForTest(i), "/p")
		})
		req := httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		cookie = flowCookieFromRec(rec)
		if cookie == nil {
			t.Fatalf("save %d: expected a flow cookie", i)
		}
	}

	// Read the final cookie back through a request, exercising the real decode path.
	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	app.Use(func(ctx *zoox.Context) {
		got := readOAuth2FlowCookie(ctx)
		flows = len(got)
		if len(got) > 0 {
			oldest = got[0].State
			newest = got[len(got)-1].State
		}
	})
	req := httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil)
	req.AddCookie(cookie)
	app.ServeHTTP(httptest.NewRecorder(), req)
	if flows != 8 {
		t.Fatalf("flow cookie entries = %d, want 8", flows)
	}
	if oldest != uniqueStateForTest(2) {
		t.Fatalf("oldest flow = %q, want %q (oldest evicted first)", oldest, uniqueStateForTest(2))
	}
	if newest != uniqueStateForTest(9) {
		t.Fatalf("newest flow = %q, want %q", newest, uniqueStateForTest(9))
	}
}

// TestOAuth2FlowCookie_DisabledWritesSession verifies flow_cookie: false keeps the
// legacy session behaviour (needed for config compatibility).
func TestOAuth2FlowCookie_DisabledWritesSession(t *testing.T) {
	disabled := false
	cfg := &OAuth2Auth{Cookies: OAuth2Cookies{FlowCookie: &disabled}}
	var sessionFlows string

	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	app.Use(func(ctx *zoox.Context) {
		saveOAuth2FlowFor(ctx, cfg, "state1", "/a")
		sessionFlows = ctx.Session().Get(sessOAuth2Flows)
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	if sessionFlows == "" {
		t.Fatal("flow_cookie disabled must write flows into the session")
	}
	if flowCookieFromRec(rec) != nil {
		t.Fatal("flow_cookie disabled must not write the flow cookie")
	}
}

// TestOAuth2FlowCookie_RejectsOpenRedirect verifies a tampered flow cookie cannot
// turn the post-login redirect into an open redirect.
func TestOAuth2FlowCookie_RejectsOpenRedirect(t *testing.T) {
	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	var redirect string
	var found bool
	app.Use(func(ctx *zoox.Context) {
		redirect, found = lookupOAuth2Flow(ctx, "state1")
	})
	cookie := &http.Cookie{
		Name:  oauth2FlowCookie,
		Value: base64FlowCookie(t, `[["state1","https://evil.example.com/phish"]]`),
	}
	req := httptest.NewRequest(http.MethodGet, "https://console.example.com/cb", nil)
	req.AddCookie(cookie)
	app.ServeHTTP(httptest.NewRecorder(), req)
	if !found {
		t.Fatal("expected the flow to be readable")
	}
	if redirect != "/" {
		t.Fatalf("absolute redirect from the client-controlled cookie must be rejected, got %q", redirect)
	}
}

// TestOAuth2FlowCookie_AbsoluteURLStoredRelative verifies the flow cookie keeps
// only the path+query of the request URL (the browser sends absolute URLs), so a
// tampered cookie can never point at another host.
func TestOAuth2FlowCookie_AbsoluteURLStoredRelative(t *testing.T) {
	cfg := &OAuth2Auth{}
	var redirect string
	var found bool

	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	app.Use(func(ctx *zoox.Context) {
		saveOAuth2FlowFor(ctx, cfg, "state1", "https://console.example.com/deep/link?tab=2")
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	cookie := flowCookieFromRec(rec)
	if cookie == nil {
		t.Fatal("expected a flow cookie")
	}

	app2 := zoox.New()
	app2.Config.SecretKey = "test-secret"
	app2.Use(func(ctx *zoox.Context) {
		redirect, found = lookupOAuth2Flow(ctx, "state1")
	})
	req := httptest.NewRequest(http.MethodGet, "https://console.example.com/cb?state=state1", nil)
	req.AddCookie(cookie)
	app2.ServeHTTP(httptest.NewRecorder(), req)
	if !found {
		t.Fatal("expected the flow to be readable from the cookie")
	}
	if redirect != "/deep/link?tab=2" {
		t.Fatalf("absolute request URL must be stored as a relative path, got %q", redirect)
	}
}
