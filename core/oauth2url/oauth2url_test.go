package oauth2url

import (
	"strings"
	"testing"
)

func TestSupports(t *testing.T) {
	cases := map[string]bool{
		"doreamon": true,
		"Doreamon": true,
		" auth0 ":  true,
		"okta":     true,
		"github":   false,
		"google":   false,
		"":         false,
	}

	for provider, want := range cases {
		if got := Supports(provider); got != want {
			t.Errorf("Supports(%q) = %v, want %v", provider, got, want)
		}
	}
}

func TestRequired(t *testing.T) {
	cases := map[string]bool{
		"doreamon": false, // has a well known default login site
		"auth0":    true,  // tenant domain
		"okta":     true,
		"github":   false,
	}

	for provider, want := range cases {
		if got := Required(provider); got != want {
			t.Errorf("Required(%q) = %v, want %v", provider, got, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"https://login.zcorky.com", "https://login.zcorky.com"},
		{"https://login.zcorky.com/", "https://login.zcorky.com"},
		{"  https://login.yss.example.com/  ", "https://login.yss.example.com"},
		{"https://login.yss.example.com/sso/", "https://login.yss.example.com/sso"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
	}
	for _, tc := range valid {
		got, err := Normalize(tc.raw)
		if err != nil {
			t.Fatalf("Normalize(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("Normalize(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	invalid := []struct {
		raw  string
		want string
	}{
		{"login.yss.example.com", "scheme must be http or https"},
		{"ftp://login.yss.example.com", "scheme must be http or https"},
		{"https://", "host is required"},
		{"https://login.yss.example.com/?tenant=1", "query or fragment is not allowed"},
		{"https://login.yss.example.com/#top", "query or fragment is not allowed"},
		{"https://user:pass@login.yss.example.com", "user info is not allowed"},
	}
	for _, tc := range invalid {
		_, err := Normalize(tc.raw)
		if err == nil {
			t.Fatalf("Normalize(%q) should fail", tc.raw)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Normalize(%q) error = %v, want containing %q", tc.raw, err, tc.want)
		}
	}
}

func TestEffective(t *testing.T) {
	if got := Effective("doreamon", " https://login.yss.example.com/ "); got != "https://login.yss.example.com" {
		t.Fatalf("Effective custom = %q", got)
	}
	if got := Effective("doreamon", ""); got != "" {
		t.Fatalf("Effective empty = %q, want empty (provider default)", got)
	}
	// An invalid value is still trimmed so the runtime does not append "//" paths;
	// startup validation is the place that rejects it.
	if got := Effective("doreamon", " login.yss.example.com/ "); got != "login.yss.example.com" {
		t.Fatalf("Effective invalid = %q", got)
	}
}

func TestValidate(t *testing.T) {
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
		{"doreamon query", "doreamon", "https://login.yss.example.com/?a=1", "query or fragment is not allowed"},
		{"auth0 requires base url", "auth0", "", "base_url is required by provider"},
		{"auth0 custom", "auth0", "https://acme.auth0.com", ""},
		{"okta requires base url", "okta", "", "base_url is required by provider"},
		{"okta custom", "okta", "https://acme.okta.com", ""},
		{"github without base url", "github", "", ""},
		{"github with base url", "github", "https://login.yss.example.com", "base_url is not supported by provider"},
		{"unknown provider", "unknown", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.provider, tc.baseURL)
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
