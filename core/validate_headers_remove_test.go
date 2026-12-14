package core

import (
	"strings"
	"testing"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
)

func validateConfigWithRequest(request service.Request) error {
	return ValidateConfig(&Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "app",
						Port:     8080,
						Protocol: "http",
						Request:  request,
					},
				},
			},
		},
	})
}

func TestValidateConfig_RequestHeadersRemove(t *testing.T) {
	t.Run("valid list accepts mixed case and hop-by-hop names", func(t *testing.T) {
		err := validateConfigWithRequest(service.Request{
			RemoveHeaders: []string{"X-Forwarded-For", "x-real-ip", "Cookie", "Accept-Encoding", "Connection"},
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
	})

	t.Run("empty entry", func(t *testing.T) {
		err := validateConfigWithRequest(service.Request{RemoveHeaders: []string{"X-Forwarded-For", "  "}})
		if err == nil || !strings.Contains(err.Error(), "empty header name") {
			t.Fatalf("expected empty header name error, got %v", err)
		}
	})

	t.Run("invalid token", func(t *testing.T) {
		err := validateConfigWithRequest(service.Request{RemoveHeaders: []string{"Bad Header"}})
		if err == nil || !strings.Contains(err.Error(), "invalid header name") {
			t.Fatalf("expected invalid header name error, got %v", err)
		}
	})

	t.Run("duplicate is case-insensitive", func(t *testing.T) {
		err := validateConfigWithRequest(service.Request{RemoveHeaders: []string{"X-Forwarded-For", "x-forwarded-for"}})
		if err == nil || !strings.Contains(err.Error(), "duplicate header name") {
			t.Fatalf("expected duplicate error, got %v", err)
		}
	})

	t.Run("host cannot be removed", func(t *testing.T) {
		err := validateConfigWithRequest(service.Request{RemoveHeaders: []string{"host"}})
		if err == nil || !strings.Contains(err.Error(), "Host cannot be removed") {
			t.Fatalf("expected Host error, got %v", err)
		}
	})

	t.Run("conflict with request.headers", func(t *testing.T) {
		err := validateConfigWithRequest(service.Request{
			Headers:       map[string]string{"x-forwarded-for": "203.0.113.9"},
			RemoveHeaders: []string{"X-Forwarded-For"},
		})
		if err == nil || !strings.Contains(err.Error(), "also appears in request.headers") {
			t.Fatalf("expected conflict error, got %v", err)
		}
	})

	t.Run("fallback backend is validated too", func(t *testing.T) {
		err := ValidateConfig(&Config{
			Port: 8080,
			Rules: []rule.Rule{
				{
					Host: "app.example.com",
					Backend: rule.Backend{
						Service: service.Service{Name: "app", Port: 8080, Protocol: "http"},
					},
				},
			},
			Fallback: rule.Backend{
				Service: service.Service{
					Name:     "fallback",
					Port:     8080,
					Protocol: "http",
					Request:  service.Request{RemoveHeaders: []string{"bad name"}},
				},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "invalid header name") {
			t.Fatalf("expected fallback validation error, got %v", err)
		}
	})
}
