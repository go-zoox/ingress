package core

import (
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
)

func newCompressionValidateConfig(compression rule.Compression) *Config {
	return &Config{
		Port:        8080,
		Compression: compression,
		Rules: []rule.Rule{{
			Host: "assets.example.com",
			Backend: rule.Backend{
				Service: service.Service{Name: "assets-svc", Port: 8080, Protocol: "http"},
			},
		}},
	}
}

func TestValidateConfig_Compression_Valid(t *testing.T) {
	cfg := newCompressionValidateConfig(rule.Compression{
		Enabled:                trueValue(),
		Algorithms:             []string{"gzip", "br"},
		Levels:                 rule.CompressionLevels{Gzip: compressionIntPtr(6)},
		MinSize:                compressionInt64Ptr(512),
		MaxSize:                compressionInt64Ptr(1048576),
		StaticExtensions:       compressionExtensionsPtr([]string{".css", ".js"}),
		MIMETypes:              []string{"text/plain"},
		ExcludePaths:           []rule.CompressionExcludePath{{Match: "/skip/*", MatchType: "prefix"}},
		UpstreamAcceptEncoding: "prefer_identity",
	})
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
}

func TestValidateConfig_Compression_Invalid(t *testing.T) {
	cases := []struct {
		name        string
		compression rule.Compression
		want        string
	}{
		{
			name:        "unknown algorithm",
			compression: rule.Compression{Enabled: trueValue(), Algorithms: []string{"brotli"}},
			want:        "unsupported compression algorithm",
		},
		{
			name:        "explicit empty algorithms",
			compression: rule.Compression{Enabled: trueValue(), Algorithms: []string{}},
			want:        "algorithms must not be empty",
		},
		{
			name:        "level out of range",
			compression: rule.Compression{Enabled: trueValue(), Levels: rule.CompressionLevels{Gzip: compressionIntPtr(12)}},
			want:        "out of range",
		},
		{
			name:        "negative min size",
			compression: rule.Compression{Enabled: trueValue(), MinSize: compressionInt64Ptr(-1)},
			want:        "min_size must be >= 0",
		},
		{
			name:        "max size below min size",
			compression: rule.Compression{Enabled: trueValue(), MinSize: compressionInt64Ptr(1024), MaxSize: compressionInt64Ptr(100)},
			want:        "max_size",
		},
		{
			name:        "extension without dot",
			compression: rule.Compression{Enabled: trueValue(), StaticExtensions: compressionExtensionsPtr([]string{"css"})},
			want:        "must start with '.'",
		},
		{
			name:        "invalid mime type",
			compression: rule.Compression{Enabled: trueValue(), MIMETypes: []string{"invalid"}},
			want:        "media type",
		},
		{
			name:        "unknown upstream mode",
			compression: rule.Compression{Enabled: trueValue(), UpstreamAcceptEncoding: "prefer_identityyy"},
			want:        "upstream_accept_encoding",
		},
		{
			name:        "unknown exclude match type",
			compression: rule.Compression{Enabled: trueValue(), ExcludePaths: []rule.CompressionExcludePath{{Match: "/skip", MatchType: "glob"}}},
			want:        "unsupported match_type",
		},
		{
			name:        "invalid exclude regexp",
			compression: rule.Compression{Enabled: trueValue(), ExcludePaths: []rule.CompressionExcludePath{{Match: "(", MatchType: "regexp"}}},
			want:        "invalid regexp",
		},
		{
			name:        "rule layer inherits validation",
			compression: rule.Compression{},
			want:        "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newCompressionValidateConfig(tc.compression)
			if tc.name == "rule layer inherits validation" {
				cfg.Compression = rule.Compression{}
				cfg.Rules[0].Compression = rule.Compression{Enabled: trueValue(), Algorithms: []string{"bogus"}}
				tc.want = "rules[0]"
			}
			err := ValidateConfig(cfg)
			if err == nil {
				t.Fatalf("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}
