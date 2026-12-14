package service

import (
	"fmt"
	"net/http"
	"strings"
)

// CanonicalHeaderName returns the canonical (MIME-cased) form of a header name.
// It trims surrounding whitespace first; an empty or invalid name is returned
// trimmed but otherwise unchanged so callers can report the original value.
func CanonicalHeaderName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return http.CanonicalHeaderKey(name)
}

// IsValidHeaderName reports whether name is a valid RFC 7230 header field name
// (a token). Invalid names are rejected at validation time instead of being
// silently dropped at request time.
func IsValidHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isTokenByte(name[i]) {
			return false
		}
	}
	return true
}

func isTokenByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z':
		return true
	case c >= 'A' && c <= 'Z':
		return true
	case c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}

// CompileRequestHeadersRemove validates request.headers_remove and returns the
// canonicalised, case-insensitively deduplicated list used at request time.
//
// Rules:
//   - every entry must be a non-empty valid header name (token)
//   - duplicates are rejected (case-insensitive) instead of silently collapsed,
//     so a typo is surfaced instead of hidden
//   - Host is rejected: rewriting the upstream Host goes through
//     request.host.rewrite / backend.service.mode, deleting it is not meaningful
//   - an entry must not also appear in request.headers (same scope); the
//     conflict is an error rather than a silent "remove wins"
func CompileRequestHeadersRemove(headers map[string]string, remove []string) ([]string, error) {
	if len(remove) == 0 {
		return nil, nil
	}

	headerNames := make(map[string]struct{}, len(headers))
	for name := range headers {
		headerNames[http.CanonicalHeaderKey(strings.TrimSpace(name))] = struct{}{}
	}

	seen := make(map[string]struct{}, len(remove))
	compiled := make([]string, 0, len(remove))
	for _, raw := range remove {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, fmt.Errorf("request.headers_remove contains an empty header name")
		}
		if !IsValidHeaderName(name) {
			return nil, fmt.Errorf("request.headers_remove: invalid header name %q", name)
		}
		canonical := http.CanonicalHeaderKey(name)
		if canonical == "Host" {
			return nil, fmt.Errorf("request.headers_remove: Host cannot be removed; use request.host.rewrite (or backend.service.mode: external) to rewrite the upstream Host")
		}
		if _, ok := headerNames[canonical]; ok {
			return nil, fmt.Errorf("request.headers_remove: %q also appears in request.headers; a header cannot be both set and removed in the same scope", canonical)
		}
		if _, ok := seen[canonical]; ok {
			return nil, fmt.Errorf("request.headers_remove: duplicate header name %q (names are case-insensitive)", canonical)
		}
		seen[canonical] = struct{}{}
		compiled = append(compiled, canonical)
	}
	return compiled, nil
}

// CompileRequestHeadersRemoveSelf validates a Service's request.headers_remove
// config and stores the compiled form on the Service.
func (s *Service) CompileRequestHeadersRemoveSelf() error {
	compiled, err := CompileRequestHeadersRemove(s.Request.Headers, s.Request.RemoveHeaders)
	if err != nil {
		return err
	}
	s.Request.RemoveHeadersCompiled = compiled
	return nil
}
