package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-zoox/ingress/core/compression"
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

func TestLoadConfigFile_NormalizesCompressionExcludePathShorthand(t *testing.T) {
	yaml := `version: v1
port: 8080
compression:
  enabled: true
  exclude_paths:
    - /global/*
    - match: ^/admin/
      match_type: regexp
rules:
  - host: assets.example.com
    compression:
      enabled: true
      exclude_paths:
        - /rule-skip
    backend:
      service:
        name: assets
        port: 3000
    paths:
      - path: ^/static/
        compression:
          exclude_paths:
            - /skip-me
        backend:
          service:
            name: static
            port: 3001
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

	global := cfg.Compression.ExcludePaths
	if len(global) != 2 || global[0].Match != "/global/*" || global[0].MatchType != "" || global[1].Match != "^/admin/" || global[1].MatchType != "regexp" {
		t.Fatalf("global compression exclude_paths not normalized: %+v", global)
	}

	ruleLevel := cfg.Rules[0].Compression.ExcludePaths
	if len(ruleLevel) != 1 || ruleLevel[0].Match != "/rule-skip" || ruleLevel[0].MatchType != "" {
		t.Fatalf("rule-level compression exclude_paths not normalized: %+v", ruleLevel)
	}

	pathLevel := cfg.Rules[0].Paths[0].Compression.ExcludePaths
	if len(pathLevel) != 1 || pathLevel[0].Match != "/skip-me" || pathLevel[0].MatchType != "" {
		t.Fatalf("path-level compression exclude_paths not normalized: %+v", pathLevel)
	}
}

func TestLoadConfigFile_DecodesCompressionLevels(t *testing.T) {
	// go-zoox/tag cannot decode YAML mappings into map[string]int (it panics with
	// "NumField of non-struct type int"), so levels is a fixed struct. This test
	// pins the YAML shape and the per-coding inheritance.
	yaml := `version: v1
port: 8080
compression:
  enabled: true
  levels:
    br: 6
    gzip: 9
rules:
  - host: assets.example.com
    compression:
      levels:
        zstd: 2
    backend:
      service:
        name: assets
        port: 3000
    paths:
      - path: ^/static/
        compression:
          levels:
            deflate: 7
        backend:
          service:
            name: static
            port: 3001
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

	global := cfg.Compression.Levels
	if global.Br == nil || *global.Br != 6 || global.Gzip == nil || *global.Gzip != 9 || global.Zstd != nil || global.Deflate != nil {
		t.Fatalf("global compression levels not decoded: %+v", global)
	}
	ruleLevels := cfg.Rules[0].Compression.Levels
	if ruleLevels.Zstd == nil || *ruleLevels.Zstd != 2 || ruleLevels.Br != nil {
		t.Fatalf("rule-level compression levels not decoded: %+v", ruleLevels)
	}
	pathLevels := cfg.Rules[0].Paths[0].Compression.Levels
	if pathLevels.Deflate == nil || *pathLevels.Deflate != 7 || pathLevels.Zstd != nil {
		t.Fatalf("path-level compression levels not decoded: %+v", pathLevels)
	}

	ing, err := compression.Compile(cfg.Compression, cfg.Rules)
	if err != nil {
		t.Fatalf("compression.Compile: %v", err)
	}
	profile := ing.For(0, 0)
	if profile == nil {
		t.Fatal("expected path profile")
	}
	if got := profile.Level(compression.Gzip); got != 9 {
		t.Fatalf("inherited gzip level = %d, want 9", got)
	}
	if got := profile.Level(compression.Brotli); got != 6 {
		t.Fatalf("inherited br level = %d, want 6", got)
	}
	if got := profile.Level(compression.Zstd); got != 2 {
		t.Fatalf("rule zstd level = %d, want 2", got)
	}
	if got := profile.Level(compression.Deflate); got != 7 {
		t.Fatalf("path deflate level = %d, want 7", got)
	}
}

func TestLoadConfigFile_DecodesCompressionExplicitEmptyExtensions(t *testing.T) {
	// `static_extensions` is a pointer so YAML can tell "omitted" (nil, use
	// defaults) from "explicitly empty" (disable the request-suffix gate). A
	// plain []string decodes an empty list to nil, silently losing the intent.
	yaml := `version: v1
port: 8080
compression:
  enabled: true
  static_extensions: []
rules:
  - host: assets.example.com
    compression:
      static_extensions: ['.js']
    backend:
      service:
        name: assets
        port: 3000
    paths:
      - path: /static
        backend:
          service:
            name: static
            port: 3001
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

	if cfg.Compression.StaticExtensions == nil {
		t.Fatal("global explicit static_extensions: [] must decode to a non-nil pointer")
	}
	if got := len(*cfg.Compression.StaticExtensions); got != 0 {
		t.Fatalf("global static_extensions len = %d, want 0", got)
	}
	if cfg.Rules[0].Compression.StaticExtensions == nil {
		t.Fatal("rule static_extensions must decode to a non-nil pointer")
	}
	if got := *cfg.Rules[0].Compression.StaticExtensions; len(got) != 1 || got[0] != ".js" {
		t.Fatalf("rule static_extensions = %#v, want [.js]", got)
	}
	if cfg.Rules[0].Paths[0].Compression.StaticExtensions != nil {
		t.Fatal("omitted path static_extensions must stay nil (inherit)")
	}

	ing, err := compression.Compile(cfg.Compression, cfg.Rules)
	if err != nil {
		t.Fatalf("compression.Compile: %v", err)
	}
	if !ing.Global.StaticRequest("/blob/opaque") {
		t.Fatal("global explicit empty list must disable the request-suffix gate")
	}
	profile := ing.For(0, 0) // rule/path override wins over the global empty gate
	if profile.StaticRequest("/blob/opaque") {
		t.Fatal("rule static_extensions [.js] must gate on the suffix")
	}
	if !profile.StaticRequest("/app.js") {
		t.Fatal("rule static_extensions [.js] must allow .js")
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
