package core

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/service"
)

func enabledAuth(typ string) service.Auth {
	enabled := true
	return service.Auth{Enabled: &enabled, Type: typ}
}

func excludeAuth(typ string, entries ...service.AuthExcludePath) service.Auth {
	auth := enabledAuth(typ)
	auth.ExcludePaths = entries
	return auth
}

func TestEffectiveAuthExcludeMatchType(t *testing.T) {
	cases := []struct {
		declared string
		match    string
		want     string
	}{
		{"", "/healthz", "exact"},
		{"auto", "/healthz", "exact"},
		{"auto", "/assets/", "prefix"},
		{"auto", "/static/*", "prefix"},
		{"auto", "^/api/v1/webhook/.*$", "regex"},
		{"auto", "/files/(a|b)", "regex"},
		{"auto", "/a+b", "regex"},
		{"AUTO", "/healthz", "exact"},
		{"exact", "/assets/", "exact"},
		{"prefix", "/assets", "prefix"},
		{"regex", "/healthz", "regex"},
	}
	for _, tc := range cases {
		got, err := effectiveAuthExcludeMatchType(tc.declared, tc.match)
		if err != nil {
			t.Fatalf("declared=%q match=%q: unexpected error %v", tc.declared, tc.match, err)
		}
		if got != tc.want {
			t.Fatalf("declared=%q match=%q: got %q want %q", tc.declared, tc.match, got, tc.want)
		}
	}
	if _, err := effectiveAuthExcludeMatchType("prefixx", "/a"); err == nil {
		t.Fatal("expected unknown match_type to fail")
	}
}

func TestCompileAuthExcludePaths(t *testing.T) {
	auth := excludeAuth("basic",
		service.AuthExcludePath{Match: "/healthz"},
		service.AuthExcludePath{Match: "/assets/"},
		service.AuthExcludePath{Match: "/static/*"},
		service.AuthExcludePath{Match: "^/api/v1/webhook/.*$"},
		service.AuthExcludePath{Match: "/explicit", MatchType: "exact"},
	)
	if err := compileAuthExcludePaths(&auth); err != nil {
		t.Fatalf("compile: %v", err)
	}
	if len(auth.CompiledExcludePaths) != 5 {
		t.Fatalf("compiled entries: got %d", len(auth.CompiledExcludePaths))
	}
	wantTypes := []string{"exact", "prefix", "prefix", "regex", "exact"}
	for i, want := range wantTypes {
		if got := auth.CompiledExcludePaths[i].MatchType; got != want {
			t.Fatalf("entry %d: got %q want %q", i, got, want)
		}
	}
	if auth.CompiledExcludePaths[2].Prefix != "/static/" {
		t.Fatalf("trailing * must be stripped, got %q", auth.CompiledExcludePaths[2].Prefix)
	}
}

func TestCompileAuthExcludePathsErrors(t *testing.T) {
	defaultCallback := service.AuthExcludePath{Match: "/oauth2/callback"}
	customCallback := service.AuthExcludePath{Match: "/login/doreamon/callback", MatchType: "exact"}
	customCallbackAuth := excludeAuth("oauth2", customCallback)
	customCallbackAuth.OAuth2.RedirectURL = "https://login.example.com/login/doreamon/callback"

	cases := []struct {
		name string
		auth service.Auth
		want string
	}{
		{"empty match", excludeAuth("basic", service.AuthExcludePath{Match: "  "}), "match is required"},
		{"unsupported type", excludeAuth("basic", service.AuthExcludePath{Match: "/a", MatchType: "glob"}), "unsupported match_type"},
		{"invalid regex", excludeAuth("basic", service.AuthExcludePath{Match: "^(/a", MatchType: "regex"}), "invalid regexp"},
		{"callback exact", excludeAuth("oauth2", defaultCallback), "authentication callback"},
		{"callback trailing slash", excludeAuth("oauth2", service.AuthExcludePath{Match: "/oauth2/callback/", MatchType: "exact"}), "authentication callback"},
		{"callback prefix", excludeAuth("oauth2", service.AuthExcludePath{Match: "/oauth2/", MatchType: "prefix"}), "authentication callback"},
		{"callback regex", excludeAuth("oauth2", service.AuthExcludePath{Match: "^/oauth2/.*$", MatchType: "regex"}), "authentication callback"},
		{"custom callback", customCallbackAuth, "authentication callback"},
		{"match all prefix", excludeAuth("basic", service.AuthExcludePath{Match: "/", MatchType: "prefix"}), "matches every path"},
		{"match all regex", excludeAuth("basic", service.AuthExcludePath{Match: "^/.*$", MatchType: "regex"}), "matches every path"},
		{"match all dotstar", excludeAuth("basic", service.AuthExcludePath{Match: "^.*$", MatchType: "regex"}), "matches every path"},
		{"duplicate", excludeAuth("basic", service.AuthExcludePath{Match: "/healthz"}, service.AuthExcludePath{Match: "/healthz"}), "duplicate"},
		{"non canonical double slash", excludeAuth("basic", service.AuthExcludePath{Match: "//a", MatchType: "exact"}), "not a canonical path"},
		{"non canonical dotdot", excludeAuth("basic", service.AuthExcludePath{Match: "/a/../b", MatchType: "exact"}), "not a canonical path"},
		{"non canonical relative", excludeAuth("basic", service.AuthExcludePath{Match: "healthz"}), "not a canonical path"},
		{"non canonical escape", excludeAuth("basic", service.AuthExcludePath{Match: "/a%2fb", MatchType: "exact"}), "not a canonical path"},
		{"auth disabled", service.Auth{Enabled: boolPtr(false), Type: "basic", ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}}}, "requires auth to be enabled"},
		{"auth type empty", service.Auth{ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}}}, "requires auth to be enabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := compileAuthExcludePaths(&tc.auth)
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestAuthExcludePathMatches(t *testing.T) {
	auth := excludeAuth("basic",
		service.AuthExcludePath{Match: "/healthz"},
		service.AuthExcludePath{Match: "/assets/"},
		service.AuthExcludePath{Match: "/static/*"},
		service.AuthExcludePath{Match: "^/api/v1/webhook/.*$"},
	)
	if err := compileAuthExcludePaths(&auth); err != nil {
		t.Fatalf("compile: %v", err)
	}

	excluded := []string{"/healthz", "/assets/app.css", "/assets/", "/static/x.js", "/static/", "/api/v1/webhook/github"}
	for _, p := range excluded {
		if !authExcludePathMatches(&auth, p) {
			t.Fatalf("%q should be excluded", p)
		}
	}
	required := []string{"/healthz-admin", "/assets", "/static", "/api/v1/webhook", "/admin", "/Assets/app.css"}
	for _, p := range required {
		if authExcludePathMatches(&auth, p) {
			t.Fatalf("%q should require auth", p)
		}
	}

	// Non-canonical paths never bypass authentication.
	for _, p := range []string{"/assets//app.css", "/assets/./app.css", "/assets/../secret", "/assets%2fapp.css", "/assets\\app.css"} {
		if authExcludePathMatches(&auth, p) {
			t.Fatalf("non-canonical path %q must not be excluded", p)
		}
	}
}

func TestAuthExcludePathMatchesFirstMatchOrder(t *testing.T) {
	auth := excludeAuth("basic",
		service.AuthExcludePath{Match: "/a/", MatchType: "prefix"},
		service.AuthExcludePath{Match: "/a/b/c", MatchType: "exact"},
	)
	if err := compileAuthExcludePaths(&auth); err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !authExcludePathMatches(&auth, "/a/b/c") {
		t.Fatal("/a/b/c should match the prefix entry")
	}
}

func TestAuthExcludePathsYAMLShapes(t *testing.T) {
	raw := []byte(`
port: 8080
rules:
  - host: app.example.com
    backend:
      type: service
      service:
        name: upstream
        port: 8080
        auth:
          type: basic
          basic:
            users:
              - username: admin
                password: secret
          exclude_paths:
            - /healthz
            - /assets/
            - match: /static/*
              match_type: prefix
            - match: ^/api/.*$
              match_type: regex
`)

	tmp, err := os.CreateTemp("", "ingress-auth-exclude-*.yaml")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		t.Fatalf("write temp file: %v", err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatalf("close temp file: %v", err)
	}

	var cfg Config
	if err := LoadConfigFile(&cfg, tmp.Name()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	auth := cfg.Rules[0].Backend.Service.Auth
	if len(auth.ExcludePaths) != 4 {
		t.Fatalf("got %d entries", len(auth.ExcludePaths))
	}
	if auth.ExcludePaths[0].Match != "/healthz" || auth.ExcludePaths[0].MatchType != "" {
		t.Fatalf("scalar entry: %+v", auth.ExcludePaths[0])
	}
	if auth.ExcludePaths[2].Match != "/static/*" || auth.ExcludePaths[2].MatchType != "prefix" {
		t.Fatalf("mapping entry: %+v", auth.ExcludePaths[2])
	}

	// Full load path: ValidateConfig accepts it and prepare compiles entries.
	if err := ValidateConfig(&cfg); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := compileAllAuthExcludePaths(&cfg); err != nil {
		t.Fatalf("compile: %v", err)
	}
	compiled := cfg.Rules[0].Backend.Service.Auth.CompiledExcludePaths
	if len(compiled) != 4 || compiled[3].Re == nil {
		t.Fatalf("validation must compile entries: %+v", compiled)
	}
}

func TestAuthExcludeCompiledJSONRoundTrip(t *testing.T) {
	auth := excludeAuth("basic",
		service.AuthExcludePath{Match: "/healthz"},
		service.AuthExcludePath{Match: "/assets/"},
		service.AuthExcludePath{Match: "^/api/v1/webhook/.*$"},
	)
	if err := compileAuthExcludePaths(&auth); err != nil {
		t.Fatalf("compile: %v", err)
	}
	// Host matchers are cached via ctx.Cache; make sure regexp survives JSON.
	raw, err := json.Marshal(auth)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var restored service.Auth
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !authExcludePathMatches(&restored, "/api/v1/webhook/x") {
		t.Fatal("regex entry lost after JSON round-trip")
	}
	if !authExcludePathMatches(&restored, "/assets/app.css") {
		t.Fatal("prefix entry lost after JSON round-trip")
	}
}
