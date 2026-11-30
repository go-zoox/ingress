package core

import (
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
)

func newIPBypassValidateConfig(patch map[string]any) *Config {
	return &Config{
		Port: 8080,
		Rules: []rule.Rule{{
			Host: "admin.example.com",
			Backend: rule.Backend{
				Service: service.Service{Name: "admin-svc", Port: 8080, Protocol: "http"},
			},
			WAFPatch: patch,
		}},
	}
}

func TestValidateConfig_IPAllowBypassPaths_Valid(t *testing.T) {
	cfg := newIPBypassValidateConfig(map[string]any{
		"enabled":            true,
		"allow":              []any{"10.0.0.0/8"},
		"allow_bypass_paths": []any{"/healthz$", "/public/"},
	})
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
}

func TestValidateConfig_IPAllowBypassPaths_RequiresAllow(t *testing.T) {
	cfg := newIPBypassValidateConfig(map[string]any{
		"enabled":            true,
		"allow_bypass_paths": []any{"/healthz$"},
	})
	err := ValidateConfig(cfg)
	if err == nil || !strings.Contains(err.Error(), "allow is empty") {
		t.Fatalf("expected empty-allow guard, got: %v", err)
	}
}

func TestValidateConfig_IPAllowBypassPaths_RequiresWAFEnabled(t *testing.T) {
	cfg := newIPBypassValidateConfig(map[string]any{
		"allow_bypass_paths": []any{"/healthz$"},
	})
	err := ValidateConfig(cfg)
	if err == nil || !strings.Contains(err.Error(), "allow_bypass_paths is set but WAF is not enabled") {
		t.Fatalf("expected WAF-enabled guard, got: %v", err)
	}
}

func TestValidateConfig_IPAllowBypassPaths_InheritsGlobalAllow(t *testing.T) {
	cfg := newIPBypassValidateConfig(map[string]any{
		"enabled":            true,
		"allow_bypass_paths": []any{"/healthz$"},
	})
	cfg.WAF = rule.WAF{Allow: []string{"10.0.0.0/8"}}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("global allow should satisfy the bypass allow gate, got: %v", err)
	}
}

func TestValidateConfig_IPAllowBypassPaths_InvalidPattern(t *testing.T) {
	cfg := newIPBypassValidateConfig(map[string]any{
		"enabled":            true,
		"allow":              []any{"10.0.0.0/8"},
		"allow_bypass_paths": []any{"("},
	})
	err := ValidateConfig(cfg)
	if err == nil || !strings.Contains(err.Error(), "invalid regexp") {
		t.Fatalf("expected invalid regexp error, got: %v", err)
	}
}

func TestValidateConfig_IPAllowBypassPaths_EmptyEntry(t *testing.T) {
	cfg := newIPBypassValidateConfig(map[string]any{
		"enabled":            true,
		"allow":              []any{"10.0.0.0/8"},
		"allow_bypass_paths": []any{"  "},
	})
	err := ValidateConfig(cfg)
	if err == nil || !strings.Contains(err.Error(), "empty pattern") {
		t.Fatalf("expected empty pattern error, got: %v", err)
	}
}

func TestValidateConfig_IPAllowBypassPaths_EmptyListIsNoop(t *testing.T) {
	for name, patch := range map[string]map[string]any{
		"disabled": {"allow_bypass_paths": []any{}},
		"enabled":  {"enabled": true, "allow_bypass_paths": []any{}},
	} {
		cfg := newIPBypassValidateConfig(patch)
		if err := ValidateConfig(cfg); err != nil {
			t.Fatalf("%s: empty allow_bypass_paths must be a no-op, got: %v", name, err)
		}
	}
}

func TestValidateConfig_IPAllowBypassPaths_GlobalValidatedWhenDisabled(t *testing.T) {
	cfg := newIPBypassValidateConfig(nil)
	cfg.WAF = rule.WAF{AllowBypassPaths: []string{"("}}
	err := ValidateConfig(cfg)
	if err == nil || !strings.Contains(err.Error(), "allow_bypass_paths") || !strings.Contains(err.Error(), "invalid regexp") {
		t.Fatalf("expected global bypass pattern error, got: %v", err)
	}
}
