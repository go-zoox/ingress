package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBuild_OAuth2_APIRequest_Gets401JSONNotRedirect reproduces the
// "authorization loop" incident: an unauthenticated fetch()/XHR used to get a
// 302 to the identity provider, follow it silently, end up on the login page or
// a cross-origin error, while the SPA kept polling its API. API callers must
// get 401 JSON instead; browser navigations keep the redirect flow.
func TestBuild_OAuth2_APIRequest_Gets401JSONNotRedirect(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 6)

	cases := []struct {
		name    string
		headers map[string]string
	}{
		{
			name: "fetch/json",
			headers: map[string]string{
				"Accept":         "application/json",
				"Sec-Fetch-Dest": "empty",
				"Sec-Fetch-Mode": "cors",
				"Sec-Fetch-Site": "same-origin",
			},
		},
		{
			name: "fetch/wildcard",
			headers: map[string]string{
				"Accept":         "*/*",
				"Sec-Fetch-Dest": "empty",
				"Sec-Fetch-Mode": "cors",
			},
		},
		{
			name: "legacy-xhr",
			headers: map[string]string{
				"Accept":           "*/*",
				"X-Requested-With": "XMLHttpRequest",
			},
		},
		{
			name:    "api-client-json-accept",
			headers: map[string]string{"Accept": "application/json"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/api/v1/config/revisions", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			ins.app.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d (Location=%q body=%q)", rec.Code, rec.Header().Get("Location"), rec.Body.String())
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("an API request must not be redirected, got Location=%q", loc)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
				t.Fatalf("expected JSON content type, got %q", ct)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Fatalf("expected Cache-Control: no-store, got %q", cc)
			}
			body := rec.Body.String()
			if !strings.Contains(body, `"status":401`) || !strings.Contains(body, `"message":"authentication required"`) {
				t.Fatalf("unexpected 401 JSON body: %q", body)
			}
			if cookies := rec.Result().Cookies(); len(cookies) != 0 {
				t.Fatalf("an API request must not start a login flow (Set-Cookie: %v)", cookies)
			}
		})
	}
}

// TestBuild_OAuth2_APIRequests_DoNotTripLoopBreaker verifies that API traffic
// neither consumes nor trips the navigation loop-breaker budget: the SPA can
// poll as much as it likes, and a later real navigation still gets its redirect.
func TestBuild_OAuth2_APIRequests_DoNotTripLoopBreaker(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 2)

	for i := 0; i < 10; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/api/v1/status", nil)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Sec-Fetch-Dest", "empty")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		rec := httptest.NewRecorder()
		ins.app.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("api request %d: expected 401, got %d", i, rec.Code)
		}
		if got := rec.Header().Get("X-Ingress-Auth-Loop"); got != "" {
			t.Fatalf("api request %d must not trip the loop breaker, got X-Ingress-Auth-Loop=%q", i, got)
		}
	}

	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation("http://oauth2.example.com/routes", nil))
	if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("a browser navigation after API polling must still redirect, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "authorize") {
		t.Fatalf("expected the provider authorize URL, got Location=%q", loc)
	}
	if got := rec.Header().Get("X-Ingress-Auth-Loop"); got != "" {
		t.Fatalf("a single navigation must not trip the loop breaker, got X-Ingress-Auth-Loop=%q", got)
	}
}

// TestBuild_OAuth2_PostAPIRequest_Gets401JSON covers non-GET API calls (e.g. a
// SPA POSTing a form) without any Accept hint.
func TestBuild_OAuth2_PostAPIRequest_Gets401JSON(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 6)

	req := httptest.NewRequest(http.MethodPost, "http://oauth2.example.com/api/v1/waf/toggle", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for an unauthenticated POST, got %d (Location=%q)", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(rec.Body.String(), `"status":401`) {
		t.Fatalf("expected the 401 JSON envelope, got %q", rec.Body.String())
	}
}

// TestBuild_OAuth2_FormPostNavigation_StillRedirects keeps browser form
// submissions (POST navigation with document dest) on the redirect flow.
func TestBuild_OAuth2_FormPostNavigation_StillRedirects(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 6)

	req := httptest.NewRequest(http.MethodPost, "http://oauth2.example.com/form", strings.NewReader("a=1"))
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected a redirect for a form navigation, got %d", rec.Code)
	}
}
