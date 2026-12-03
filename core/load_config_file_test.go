package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigFile_NormalizesAuthExcludePathShorthand(t *testing.T) {
	yaml := `version: v1
port: 8080
rules:
  - host: app.example.com
    backend:
      service:
        name: app
        port: 3000
        auth:
          type: basic
          basic:
            users:
              - username: admin
                password: admin123
          exclude_paths:
            - /healthz
            - match: /static/*
              match_type: prefix
    paths:
      - path: ^/api/
        backend:
          service:
            name: api
            port: 3001
            auth:
              type: bearer
              bearer:
                tokens: [tok]
              exclude_paths:
                - /api/healthz
fallback:
  service:
    name: fallback
    port: 3002
    auth:
      type: basic
      basic:
        users:
          - username: admin
            password: admin123
      exclude_paths:
        - /fallback-healthz
`
	dir := t.TempDir()
	path := filepath.Join(dir, "ingress.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var cfg Config
	if err := LoadConfigFile(&cfg, path); err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}

	ruleAuth := cfg.Rules[0].Backend.Service.Auth
	if len(ruleAuth.ExcludePaths) != 2 || ruleAuth.ExcludePaths[0].Match != "/healthz" || ruleAuth.ExcludePaths[0].MatchType != "" {
		t.Fatalf("rule-level exclude_paths not normalized: %+v", ruleAuth.ExcludePaths)
	}
	if ruleAuth.ExcludePaths[1].Match != "/static/*" || ruleAuth.ExcludePaths[1].MatchType != "prefix" {
		t.Fatalf("explicit mapping entry changed: %+v", ruleAuth.ExcludePaths[1])
	}

	pathAuth := cfg.Rules[0].Paths[0].Backend.Service.Auth
	if len(pathAuth.ExcludePaths) != 1 || pathAuth.ExcludePaths[0].Match != "/api/healthz" {
		t.Fatalf("path-level exclude_paths not normalized: %+v", pathAuth.ExcludePaths)
	}

	if len(cfg.Fallback.Service.Auth.ExcludePaths) != 1 || cfg.Fallback.Service.Auth.ExcludePaths[0].Match != "/fallback-healthz" {
		t.Fatalf("fallback exclude_paths not normalized: %+v", cfg.Fallback.Service.Auth.ExcludePaths)
	}
}

func TestLoadConfigFile_LeavesOtherConfigUntouched(t *testing.T) {
	yaml := `version: v1
port: 9090
rules:
  - host: plain.example.com
    backend:
      service:
        name: plain
        port: 3000
`
	dir := t.TempDir()
	path := filepath.Join(dir, "ingress.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var cfg Config
	if err := LoadConfigFile(&cfg, path); err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if cfg.Port != 9090 || len(cfg.Rules) != 1 || cfg.Rules[0].Host != "plain.example.com" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}
