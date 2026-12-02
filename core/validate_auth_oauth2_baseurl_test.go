package core

import (
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/service"
)

func oauth2AuthConfig(provider, baseURL string) service.Auth {
	return service.Auth{
		Type: "oauth2",
		OAuth2: service.OAuth2Auth{
			Provider:     provider,
			ClientID:     "client-id",
			ClientSecret: "client-secret",
			BaseURL:      baseURL,
		},
	}
}

// validateServiceAuth must fail fast on an unusable oauth2 base url instead of
// letting the first login redirect to a broken authorize url.
func TestValidateServiceAuth_OAuth2BaseURL(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		baseURL  string
		wantErr  string
	}{
		{"doreamon default", "doreamon", "", ""},
		{"doreamon custom", "doreamon", "https://login.yss.example.com", ""},
		{"doreamon custom with slash", "doreamon", "https://login.yss.example.com/", ""},
		{"doreamon invalid", "doreamon", "login.yss.example.com", "scheme must be http or https"},
		{"doreamon query", "doreamon", "https://login.yss.example.com/?tenant=1", "query or fragment is not allowed"},
		{"github with base url", "github", "https://login.yss.example.com", "base_url is not supported by provider"},
		{"auth0 requires base url", "auth0", "", "base_url is required by provider"},
		{"auth0 custom", "auth0", "https://acme.auth0.com", ""},
		{"okta requires base url", "okta", "", "base_url is required by provider"},
		{"okta custom", "okta", "https://acme.okta.com", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateServiceAuth(oauth2AuthConfig(tc.provider, tc.baseURL), "rule[0].backend.service.auth")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "rule[0].backend.service.auth") {
				t.Fatalf("validation error must keep the config location, got %v", err)
			}
		})
	}
}

// The oauth2 base url must stay optional for providers without one, so an existing
// config keeps validating exactly as before.
func TestValidateServiceAuth_OAuth2BaseURLOptionalForLegacyProviders(t *testing.T) {
	for _, provider := range []string{"github", "gitlab", "google", "microsoft", "feishu", "slack", "kakao"} {
		t.Run(provider, func(t *testing.T) {
			if err := validateServiceAuth(oauth2AuthConfig(provider, ""), "rule[0]"); err != nil {
				t.Fatalf("provider %q without base url must keep validating: %v", provider, err)
			}
		})
	}
}
