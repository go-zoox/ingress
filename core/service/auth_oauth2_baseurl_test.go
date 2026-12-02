package service

import (
	"net/http"
	"strings"
	"testing"
)

// The doreamon (哆啦A梦) logout / authorize endpoints are selected by the provider
// package, so a configured base url must move the whole authorize redirect.

func TestValidateOAuth2_DoreamonDefaultBaseURL(t *testing.T) {
	svc := doreamonTestService("")

	rec, err := serveOAuth2(t, svc, http.MethodGet, "https://example.com/app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "https://login.zcorky.com/v2/authorize?") {
		t.Fatalf("expected the legacy login site, got %q", location)
	}
}

func TestValidateOAuth2_DoreamonCustomBaseURL(t *testing.T) {
	svc := doreamonTestService("")
	svc.Auth.OAuth2.BaseURL = " https://login.yss.example.com/ "

	rec, err := serveOAuth2(t, svc, http.MethodGet, "https://example.com/app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "https://login.yss.example.com/v2/authorize?") {
		t.Fatalf("expected the configured login site, got %q", location)
	}
	if strings.Contains(location, "login.zcorky.com") {
		t.Fatalf("must not fall back to the legacy login site: %q", location)
	}
	// the trailing slash of the configured value must not leak into the endpoint
	if strings.Contains(location, "example.com//v2/authorize") {
		t.Fatalf("base url was not normalized: %q", location)
	}
}

func TestValidateOAuth2_Auth0CustomBaseURL(t *testing.T) {
	svc := &Service{
		Auth: Auth{
			Type: "oauth2",
			OAuth2: OAuth2Auth{
				Provider:     "auth0",
				ClientID:     "c0602c25a2fafd47524f0f254856ff34",
				ClientSecret: "secret",
				BaseURL:      "https://acme.auth0.com",
			},
		},
	}

	rec, err := serveOAuth2(t, svc, http.MethodGet, "https://example.com/app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "https://acme.auth0.com/authorize?") {
		t.Fatalf("expected the auth0 tenant authorize url, got %q", location)
	}
}
