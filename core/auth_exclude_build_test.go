package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
)

func buildAuthExcludeConfig(host string, auth service.Auth) *Config {
	return &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: host,
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "127.0.0.1",
						Port:     9999, // unreachable: reaching the proxy proves auth was skipped
						Auth:     auth,
					},
				},
			},
		},
	}
}

func buildAuthExcludeTestCore(t *testing.T, cfg *Config) *core {
	t.Helper()
	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	return ins
}

func serveAuthExcludeRequest(ins *core, host, path, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	return rec
}

func basicAuthUsers() []service.BasicUser {
	return []service.BasicUser{{Username: "admin", Password: "admin123"}}
}

func TestBuild_AuthExcludePaths_SkipsBasicAuth(t *testing.T) {
	cfg := buildAuthExcludeConfig("secure.example.com", service.Auth{
		Type:  "basic",
		Basic: service.BasicAuth{Users: basicAuthUsers()},
		ExcludePaths: []service.AuthExcludePath{
			{Match: "/healthz"},
			{Match: "/assets/"},
			{Match: "^/api/v1/webhook/.*$"},
		},
	})
	ins := buildAuthExcludeTestCore(t, cfg)

	for _, path := range []string{"/healthz", "/assets/app.css", "/api/v1/webhook/github"} {
		rec := serveAuthExcludeRequest(ins, "secure.example.com", path, "")
		if rec.Code == http.StatusUnauthorized {
			t.Fatalf("excluded path %q must skip auth, got 401", path)
		}
	}

	for _, path := range []string{"/", "/private", "/healthz/extra", "/assets"} {
		rec := serveAuthExcludeRequest(ins, "secure.example.com", path, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("path %q must still require auth, got %d", path, rec.Code)
		}
	}
}

func TestBuild_AuthExcludePaths_NonCanonicalPathStillRequiresAuth(t *testing.T) {
	cfg := buildAuthExcludeConfig("secure.example.com", service.Auth{
		Type:         "basic",
		Basic:        service.BasicAuth{Users: basicAuthUsers()},
		ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}},
	})
	ins := buildAuthExcludeTestCore(t, cfg)

	for _, path := range []string{"//healthz", "/a/../healthz", "/healthz%2f"} {
		rec := serveAuthExcludeRequest(ins, "secure.example.com", path, "")
		if rec.Code == http.StatusOK || rec.Code == http.StatusBadGateway {
			t.Fatalf("non-canonical path %q must not be exempted, got %d", path, rec.Code)
		}
	}
}

func TestBuild_AuthExcludePaths_SkipsOAuth2SessionRedirect(t *testing.T) {
	cfg := buildAuthExcludeConfig("sso.example.com", service.Auth{
		Type: "oauth2",
		OAuth2: service.OAuth2Auth{
			Provider:     "github",
			ClientID:     "client-id",
			ClientSecret: "client-secret",
			RedirectURL:  "https://sso.example.com/oauth2/callback",
		},
		ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}},
	})
	ins := buildAuthExcludeTestCore(t, cfg)

	excluded := serveAuthExcludeRequest(ins, "sso.example.com", "/healthz", "")
	if excluded.Code == http.StatusFound || excluded.Code == http.StatusTemporaryRedirect {
		t.Fatalf("excluded path must skip the OAuth2 session redirect, got %d", excluded.Code)
	}

	gated := serveAuthExcludeRequest(ins, "sso.example.com", "/console", "")
	if gated.Code != http.StatusFound && gated.Code != http.StatusTemporaryRedirect {
		t.Fatalf("non-excluded path must redirect to the provider, got %d", gated.Code)
	}
}

func TestBuild_AuthExcludePaths_DoesNotBypassWAF(t *testing.T) {
	cfg := buildAuthExcludeConfig("secure.example.com", service.Auth{
		Type:         "basic",
		Basic:        service.BasicAuth{Users: basicAuthUsers()},
		ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}},
	})
	cfg.WAF = rule.WAF{
		Enabled:        true,
		DisableBuiltin: true,
		Deny:           []string{"10.0.0.0/8"},
	}
	ins := buildAuthExcludeTestCore(t, cfg)

	blocked := serveAuthExcludeRequest(ins, "secure.example.com", "/healthz", "10.1.2.3:1234")
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("WAF must still block an exempted path, got %d", blocked.Code)
	}

	allowed := serveAuthExcludeRequest(ins, "secure.example.com", "/healthz", "198.51.100.7:1234")
	if allowed.Code == http.StatusUnauthorized || allowed.Code == http.StatusForbidden {
		t.Fatalf("outside the deny range the exempted path should reach the proxy, got %d", allowed.Code)
	}
}

func TestBuild_AccessLog_AuthSkipFlag(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://secure.example.com/healthz", nil)
	withFlag := buildAccessLogExtraFields(req, accessLogMeta{AuthSkip: true})
	if !strings.Contains(withFlag, "auth_skip=1") {
		t.Fatalf("expected auth_skip=1, got %q", withFlag)
	}
	withoutFlag := buildAccessLogExtraFields(req, accessLogMeta{})
	if strings.Contains(withoutFlag, "auth_skip") {
		t.Fatalf("auth_skip must be omitted when not skipped, got %q", withoutFlag)
	}
}
