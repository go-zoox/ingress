package core

import (
	"strings"
	"testing"
)

func TestEffectiveAdminAuthType(t *testing.T) {
	if EffectiveAdminAuthType("") != "none" {
		t.Fatal("empty auth type should default to none")
	}
	if EffectiveAdminAuthType("basic") != "basic" {
		t.Fatal("expected basic")
	}
	if EffectiveAdminAuthType("oauth") != "oauth" {
		t.Fatal("expected oauth")
	}
	if EffectiveAdminAuthType("NONE") != "none" {
		t.Fatal("expected normalized none")
	}
	if EffectiveAdminAuthType("unknown") != "none" {
		t.Fatal("unknown auth type should default to none")
	}
}

func TestAdminAuthValidateDefaultNone(t *testing.T) {
	if err := (AdminAuth{}).Validate(); err != nil {
		t.Fatalf("default admin auth should validate: %v", err)
	}
}

func TestAdminAuthValidateOAuthBaseURL(t *testing.T) {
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := AdminAuth{
				Type: "oauth",
				OAuth: AdminAuthOAuth{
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
		})
	}
}
