package core

import (
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
)

func newAuthExcludeValidateConfig(auth service.Auth) *Config {
	return &Config{
		Port: 8080,
		Rules: []rule.Rule{{
			Host: "secure.example.com",
			Backend: rule.Backend{
				Service: service.Service{Name: "secure-svc", Port: 8080, Protocol: "http", Auth: auth},
			},
		}},
	}
}

func TestValidateConfig_AuthExcludePaths_Valid(t *testing.T) {
	cfg := newAuthExcludeValidateConfig(service.Auth{
		Type:  "basic",
		Basic: service.BasicAuth{Users: basicAuthUsers()},
		ExcludePaths: []service.AuthExcludePath{
			{Match: "/healthz"},
			{Match: "/static/*", MatchType: "prefix"},
			{Match: "^/api/v1/webhook/.*$"},
		},
	})
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
}

func TestValidateConfig_AuthExcludePaths_RequiresEnabledAuth(t *testing.T) {
	disabled := false
	for name, auth := range map[string]service.Auth{
		"enabled false": {Enabled: &disabled, Type: "basic", ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}}},
		"empty type":    {ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}}},
	} {
		t.Run(name, func(t *testing.T) {
			err := ValidateConfig(newAuthExcludeValidateConfig(auth))
			if err == nil || !strings.Contains(err.Error(), "requires auth to be enabled") {
				t.Fatalf("expected enabled-auth guard, got: %v", err)
			}
		})
	}
}

func TestValidateConfig_AuthExcludePaths_RejectsCallback(t *testing.T) {
	cfg := newAuthExcludeValidateConfig(service.Auth{
		Type: "oauth2",
		OAuth2: service.OAuth2Auth{
			Provider:     "github",
			ClientID:     "id",
			ClientSecret: "secret",
			RedirectURL:  "https://secure.example.com/oauth2/callback",
		},
		ExcludePaths: []service.AuthExcludePath{{Match: "/oauth2/callback"}},
	})
	err := ValidateConfig(cfg)
	if err == nil || !strings.Contains(err.Error(), "authentication callback") {
		t.Fatalf("expected callback guard, got: %v", err)
	}
}

func TestValidateConfig_AuthExcludePaths_PathLevelLocation(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{{
			Host: "secure.example.com",
			Backend: rule.Backend{
				Redirect: rule.Redirect{URL: "https://secure.example.com/"},
			},
			Paths: []rule.Path{{
				Path: "/",
				Backend: rule.Backend{
					Service: service.Service{
						Name: "secure-svc", Port: 8080, Protocol: "http",
						Auth: service.Auth{
							Type:         "basic",
							Basic:        service.BasicAuth{Users: basicAuthUsers()},
							ExcludePaths: []service.AuthExcludePath{{Match: "/"}},
						},
					},
				},
			}},
		}},
	}
	err := ValidateConfig(cfg)
	if err == nil {
		t.Fatal("expected matches-every-path rejection")
	}
	if !strings.Contains(err.Error(), `path="/"`) || !strings.Contains(err.Error(), ".service.auth") {
		t.Fatalf("expected path-level location in error, got: %v", err)
	}
}

func TestValidateConfig_AuthExcludePaths_Fallback(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Fallback: rule.Backend{
			Service: service.Service{
				Name: "fallback-svc", Port: 8080, Protocol: "http",
				Auth: service.Auth{
					Type:         "basic",
					Basic:        service.BasicAuth{Users: basicAuthUsers()},
					ExcludePaths: []service.AuthExcludePath{{Match: "/healthz"}},
				},
			},
		},
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("expected valid fallback exclude_paths, got: %v", err)
	}
}
