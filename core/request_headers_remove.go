package core

import (
	"fmt"

	"github.com/go-zoox/ingress/core/service"
)

// compileAllRequestHeadersRemove validates request.headers_remove on every
// service backend (rule, path, fallback) and stores the canonicalised,
// deduplicated list in Request.RemoveHeadersCompiled for request-time use.
//
// Validation errors are surfaced by service.Service.Validate (called from
// core/validate.go), which carries the YAML location; this pass exists for the
// request-time compiled form and mirrors compileAllAuthExcludePaths.
func compileAllRequestHeadersRemove(cfg *Config) error {
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		if err := compileServiceRequestHeadersRemove(&r.Backend.Service); err != nil {
			return fmt.Errorf("rules[%d].backend.service: %w", i, err)
		}
		for j := range r.Paths {
			if err := compileServiceRequestHeadersRemove(&r.Paths[j].Backend.Service); err != nil {
				return fmt.Errorf("rules[%d].paths[%d].backend.service: %w", i, j, err)
			}
		}
	}
	if err := compileServiceRequestHeadersRemove(&cfg.Fallback.Service); err != nil {
		return fmt.Errorf("fallback.service: %w", err)
	}
	return nil
}

func compileServiceRequestHeadersRemove(s *service.Service) error {
	if s == nil || len(s.Request.RemoveHeaders) == 0 {
		return nil
	}
	return s.CompileRequestHeadersRemoveSelf()
}
