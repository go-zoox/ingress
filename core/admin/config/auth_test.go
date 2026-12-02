package config

import (
	"strings"
	"testing"
)

func TestEffectiveAuthType(t *testing.T) {
	if EffectiveAuthType("") != "none" {
		t.Fatal("empty auth type should default to none")
	}
	if EffectiveAuthType("basic") != "basic" {
		t.Fatal("expected basic")
	}
	if EffectiveAuthType("oauth") != "oauth" {
		t.Fatal("expected oauth")
	}
	if EffectiveAuthType("unknown") != "none" {
		t.Fatal("unknown auth type should default to none")
	}
}

func TestAuthValidateDefaultNone(t *testing.T) {
	if err := (&Auth{}).Validate(); err != nil {
		t.Fatalf("default auth should validate: %v", err)
	}
}

func TestAuthValidateOAuthBaseURL(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		baseURL  string
		wantErr  string
	}{
		{name: "doreamon default", provider: "doreamon", baseURL: "", wantErr: ""},
		{name: "doreamon custom", provider: "doreamon", baseURL: "https://login.yss.example.com", wantErr: ""},
		{name: "doreamon invalid", provider: "doreamon", baseURL: "login.yss.example.com", wantErr: "scheme must be http or https"},
		{name: "github with base url", provider: "github", baseURL: "https://login.yss.example.com", wantErr: "base_url is not supported by provider"},
		{name: "auth0 requires base url", provider: "auth0", baseURL: "", wantErr: "base_url is required by provider"},
		{name: "auth0 custom", provider: "auth0", baseURL: "https://acme.auth0.com", wantErr: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &Auth{
				Type: "oauth",
				OAuth: AuthOAuth{
					Provider:     tc.provider,
					ClientID:     "client-id",
					ClientSecret: "client-secret",
					BaseURL:      tc.baseURL,
				},
			}
			err := a.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "admin.auth.oauth") {
				t.Fatalf("validation error must carry the admin.auth.oauth prefix, got %v", err)
			}
		})
	}
}
