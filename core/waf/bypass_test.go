package waf

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
)

func newBypassProfile(t *testing.T, m rule.WAF) *Profile {
	t.Helper()
	prof, err := compileProfile(0, m)
	if err != nil {
		t.Fatalf("compileProfile: %v", err)
	}
	return prof
}

func newWAFRequest(remoteAddr, path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	r.RemoteAddr = remoteAddr
	return r
}

func TestCompileAllowBypassPaths(t *testing.T) {
	t.Parallel()

	t.Run("anchors at path start", func(t *testing.T) {
		paths, err := compileAllowBypassPaths([]string{"/healthz$", "/public/"}, "waf.allow_bypass_paths")
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) != 2 {
			t.Fatalf("expected 2 patterns, got %d", len(paths))
		}
		if !paths[0].MatchString("/healthz") || paths[0].MatchString("/x/healthz") {
			t.Fatal("/healthz$ must match exactly /healthz")
		}
		if !paths[1].MatchString("/public/logo.svg") || paths[1].MatchString("/publicity") {
			t.Fatal("/public/ must be a prefix match")
		}
	})

	t.Run("invalid regex", func(t *testing.T) {
		_, err := compileAllowBypassPaths([]string{"("}, "waf.allow_bypass_paths")
		if err == nil || !strings.Contains(err.Error(), "invalid regexp") {
			t.Fatalf("expected invalid regexp error, got %v", err)
		}
	})

	t.Run("empty entry", func(t *testing.T) {
		_, err := compileAllowBypassPaths([]string{"  "}, "waf.allow_bypass_paths")
		if err == nil || !strings.Contains(err.Error(), "empty pattern") {
			t.Fatalf("expected empty pattern error, got %v", err)
		}
	})
}

func TestCompileIngress_ValidatesBypassPathsWhenDisabled(t *testing.T) {
	t.Parallel()

	_, _, err := CompileIngress(rule.WAF{AllowBypassPaths: []string{"("}}, nil)
	if err == nil || !strings.Contains(err.Error(), "waf.allow_bypass_paths") {
		t.Fatalf("global bypass pattern must be validated while disabled, got %v", err)
	}

	rules := []rule.Rule{{
		Host: "x",
		WAFPatch: map[string]any{
			"allow_bypass_paths": []any{"["},
		},
	}}
	_, _, err = CompileIngress(rule.WAF{}, rules)
	if err == nil || !strings.Contains(err.Error(), "rules[0].waf.allow_bypass_paths") {
		t.Fatalf("per-route bypass pattern must be validated while disabled, got %v", err)
	}
}

func TestMergePatch_AllowBypassPaths(t *testing.T) {
	t.Parallel()

	merged, err := MergePatch(rule.WAF{Enabled: true, AllowBypassPaths: []string{"/old$"}}, map[string]any{
		"allow_bypass_paths": []any{"/healthz$", "/public/"},
	}, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(merged.AllowBypassPaths) != 2 || merged.AllowBypassPaths[0] != "/healthz$" {
		t.Fatalf("allow_bypass_paths should replace the baseline list, got %#v", merged.AllowBypassPaths)
	}
}

func TestCheckRequestWithMeta_AllowBypassPaths(t *testing.T) {
	t.Parallel()

	prof := newBypassProfile(t, rule.WAF{
		Enabled:          true,
		DisableBuiltin:   true,
		Allow:            []string{"10.0.0.0/8"},
		Deny:             []string{"203.0.113.66"},
		AllowBypassPaths: []string{"/healthz$", "/public/"},
	})

	t.Run("outside allow, public path bypasses", func(t *testing.T) {
		res := CheckRequestWithMeta(prof, newWAFRequest("198.51.100.23:1234", "/healthz"), "example.com", "/healthz", http.MethodGet, nil)
		if res.Blocked || !res.IPAllowBypass {
			t.Fatalf("expected bypass, got %#v", res)
		}
	})

	t.Run("outside allow, protected path blocked", func(t *testing.T) {
		res := CheckRequestWithMeta(prof, newWAFRequest("198.51.100.23:1234", "/admin"), "example.com", "/admin", http.MethodGet, nil)
		if !res.Blocked || res.IPAllowBypass {
			t.Fatalf("expected block, got %#v", res)
		}
	})

	t.Run("allowed IP is not marked as bypass", func(t *testing.T) {
		res := CheckRequestWithMeta(prof, newWAFRequest("10.1.2.3:1234", "/healthz"), "example.com", "/healthz", http.MethodGet, nil)
		if res.Blocked || res.IPAllowBypass {
			t.Fatalf("allowlisted IP must not be marked as bypass, got %#v", res)
		}
	})

	t.Run("deny always wins", func(t *testing.T) {
		res := CheckRequestWithMeta(prof, newWAFRequest("203.0.113.66:1234", "/healthz"), "example.com", "/healthz", http.MethodGet, nil)
		if !res.Blocked || res.IPAllowBypass {
			t.Fatalf("deny must take precedence over bypass, got %#v", res)
		}
	})

	t.Run("prefix match", func(t *testing.T) {
		res := CheckRequestWithMeta(prof, newWAFRequest("198.51.100.23:1234", "/public/logo.svg"), "example.com", "/public/logo.svg", http.MethodGet, nil)
		if res.Blocked || !res.IPAllowBypass {
			t.Fatalf("prefix path should bypass, got %#v", res)
		}
	})

	for _, path := range []string{
		"/public/../admin",
		"/public/./admin",
		"//public/x",
		`/public\..\admin`,
		"/public/%2e%2e/admin",
		"/publicity",
	} {
		path := path
		t.Run("not bypassed: "+path, func(t *testing.T) {
			res := CheckRequestWithMeta(prof, newWAFRequest("198.51.100.23:1234", path), "example.com", path, http.MethodGet, nil)
			if !res.Blocked || res.IPAllowBypass {
				t.Fatalf("path %q must not bypass, got %#v", path, res)
			}
		})
	}
}

func TestCheckRequestWithMeta_BypassStillRunsSignatures(t *testing.T) {
	t.Parallel()

	prof := newBypassProfile(t, rule.WAF{
		Enabled:          true,
		DisableBuiltin:   true,
		Allow:            []string{"10.0.0.0/8"},
		AllowBypassPaths: []string{"/healthz/"},
		Rules: []rule.WAFRule{{
			ID:      "attack",
			Pattern: "attack",
			Type:    "regex",
			Targets: []string{"path"},
		}},
	})

	res := CheckRequestWithMeta(prof, newWAFRequest("198.51.100.23:1234", "/healthz/attack"), "example.com", "/healthz/attack", http.MethodGet, nil)
	if !res.Blocked || !res.IPAllowBypass {
		t.Fatalf("signature must still block a bypassed path, got %#v", res)
	}
}

func TestCheckRequest_CompatibilityWrapper(t *testing.T) {
	t.Parallel()

	prof := newBypassProfile(t, rule.WAF{
		Enabled:          true,
		DisableBuiltin:   true,
		Allow:            []string{"10.0.0.0/8"},
		AllowBypassPaths: []string{"/healthz$"},
	})
	if CheckRequest(prof, newWAFRequest("198.51.100.23:1234", "/healthz"), "example.com", "/healthz", http.MethodGet, nil) {
		t.Fatal("compatibility wrapper should return the bypassed request as not blocked")
	}
	if !CheckRequest(prof, newWAFRequest("198.51.100.23:1234", "/admin"), "example.com", "/admin", http.MethodGet, nil) {
		t.Fatal("compatibility wrapper should return protected paths as blocked")
	}
}

func TestIsCanonicalRequestPath(t *testing.T) {
	t.Parallel()

	valid := []string{"/", "/healthz", "/public/", "/a/b/c", "/a%20b"}
	for _, path := range valid {
		if !isCanonicalRequestPath(path) {
			t.Fatalf("expected canonical: %q", path)
		}
	}
	invalid := []string{"", "healthz", "//x", "/a//b", "/a/../b", "/a/./b", `\x`, "/a\x00b", "/a/%2e%2e/b", "/a/%2F/b"}
	for _, path := range invalid {
		if isCanonicalRequestPath(path) {
			t.Fatalf("expected non-canonical: %q", path)
		}
	}
}
