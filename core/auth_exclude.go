package core

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/go-zoox/ingress/core/service"
)

// authExcludeRegexpMetachars are the host/path pattern characters that switch
// auth.exclude_paths[] match_type auto to regex (same inference as host_type).
// '*' is deliberately excluded: a trailing '*' means prefix, not regex.
const authExcludeRegexpMetachars = `()[]^$|+?\`

var authExcludeMatchAllProbes = []string{"/", "/healthz", "/a/b", "/a/b/c", "/x-y_z"}

// effectiveAuthExcludeMatchType resolves match_type for one entry.
//
// auto inference:
//   - contains regexp metacharacters ()[]^$|+?\ -> regex
//   - ends with '/' or '*'                    -> prefix
//   - otherwise                               -> exact
func effectiveAuthExcludeMatchType(declared, match string) (string, error) {
	declared = strings.ToLower(strings.TrimSpace(declared))
	if declared == "" || declared == "auto" {
		if strings.ContainsAny(match, authExcludeRegexpMetachars) {
			return "regex", nil
		}
		if strings.HasSuffix(match, "/") || strings.HasSuffix(match, "*") {
			return "prefix", nil
		}
		return "exact", nil
	}
	switch declared {
	case "exact", "prefix", "regex":
		return declared, nil
	default:
		return "", fmt.Errorf("unsupported match_type %q (use auto, exact, prefix, or regex)", declared)
	}
}

// compileAuthExcludePaths compiles auth.exclude_paths and validates it.
// The compiled result is stored on auth.CompiledExcludePaths (not YAML-facing).
func compileAuthExcludePaths(auth *service.Auth) error {
	if len(auth.ExcludePaths) == 0 {
		auth.CompiledExcludePaths = nil
		return nil
	}
	if !auth.IsEnabled() {
		return fmt.Errorf("exclude_paths requires auth to be enabled (auth.enabled is false or auth.type is empty)")
	}

	callbacks := auth.CallbackPaths()
	compiled := make([]service.AuthExcludePathCompiled, 0, len(auth.ExcludePaths))
	seen := make(map[string]struct{}, len(auth.ExcludePaths))

	for i, entry := range auth.ExcludePaths {
		match := strings.TrimSpace(entry.Match)
		if match == "" {
			return fmt.Errorf("exclude_paths[%d]: match is required", i)
		}

		matchType, err := effectiveAuthExcludeMatchType(entry.MatchType, match)
		if err != nil {
			return fmt.Errorf("exclude_paths[%d]: %w", i, err)
		}

		c := service.AuthExcludePathCompiled{Match: match, MatchType: matchType}
		switch matchType {
		case "exact":
			if !isCanonicalAuthExcludePath(match) {
				return fmt.Errorf("exclude_paths[%d]: %q is not a canonical path (must start with '/', no query/hash, no '\\\\', NUL, '//', '.'/'..' segments or %%2e/%%2f/%%5c escapes)", i, match)
			}
			c.Exact = match
		case "prefix":
			prefix := strings.TrimSuffix(match, "*")
			if prefix == "" {
				prefix = "/"
			}
			if !isCanonicalAuthExcludePath(prefix) {
				return fmt.Errorf("exclude_paths[%d]: %q is not a canonical path (must start with '/', no query/hash, no '\\\\', NUL, '//', '.'/'..' segments or %%2e/%%2f/%%5c escapes)", i, match)
			}
			if prefix == "/" {
				return fmt.Errorf("exclude_paths[%d]: %q matches every path and would disable authentication; remove it or use a narrower prefix", i, match)
			}
			c.Prefix = prefix
		case "regex":
			re, err := regexp.Compile(match)
			if err != nil {
				return fmt.Errorf("exclude_paths[%d]: invalid regexp %q: %w", i, match, err)
			}
			if authExcludeRegexpMatchesAll(re) {
				return fmt.Errorf("exclude_paths[%d]: regexp %q matches every path and would disable authentication; remove it or use a narrower pattern", i, match)
			}
			c.Re = re
		}

		key := c.MatchType + "\x00" + c.Match
		if _, ok := seen[key]; ok {
			return fmt.Errorf("exclude_paths[%d]: duplicate entry %q (%s)", i, match, matchType)
		}
		seen[key] = struct{}{}

		for _, callback := range callbacks {
			if authExcludePathMatchesCallback(c, callback) {
				return fmt.Errorf("exclude_paths[%d]: %q would exempt the authentication callback %q and break the login flow", i, match, callback)
			}
		}

		compiled = append(compiled, c)
	}

	auth.CompiledExcludePaths = compiled
	return nil
}

// compileAllAuthExcludePaths compiles auth.exclude_paths for every configured backend.
func compileAllAuthExcludePaths(cfg *Config) error {
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		if err := compileAuthExcludePaths(&r.Backend.Service.Auth); err != nil {
			return fmt.Errorf("rules[%d].backend.service.auth: %w", i, err)
		}
		for j := range r.Paths {
			if err := compileAuthExcludePaths(&r.Paths[j].Backend.Service.Auth); err != nil {
				return fmt.Errorf("rules[%d].paths[%d].backend.service.auth: %w", i, j, err)
			}
		}
	}
	if err := compileAuthExcludePaths(&cfg.Fallback.Service.Auth); err != nil {
		return fmt.Errorf("fallback.service.auth: %w", err)
	}
	return nil
}

// validateAuthExcludePaths validates auth.exclude_paths and produces the loc-scoped
// error message used by `ingress validate`.
func validateAuthExcludePaths(auth service.Auth, loc string) error {
	authCopy := auth
	if err := compileAuthExcludePaths(&authCopy); err != nil {
		return fmt.Errorf("%s.auth: %w", loc, err)
	}
	return nil
}

func authExcludeRegexpMatchesAll(re *regexp.Regexp) bool {
	if re == nil {
		return false
	}
	for _, probe := range authExcludeMatchAllProbes {
		if !re.MatchString(probe) {
			return false
		}
	}
	return true
}

func authExcludePathMatchesCallback(c service.AuthExcludePathCompiled, callback string) bool {
	switch c.MatchType {
	case "exact":
		return sameAuthExcludeCallbackPath(c.Exact, callback)
	case "prefix":
		return strings.HasPrefix(callback, c.Prefix)
	case "regex":
		return c.Re != nil && (c.Re.MatchString(callback) || c.Re.MatchString(callback+"/"))
	}
	return false
}

func sameAuthExcludeCallbackPath(a, b string) bool {
	return a == b || strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// authExcludePathMatches reports whether path is exempted from authentication.
// Non-canonical paths never match (fail closed).
func authExcludePathMatches(auth *service.Auth, path string) bool {
	if auth == nil || len(auth.CompiledExcludePaths) == 0 {
		return false
	}
	if !isCanonicalAuthExcludePath(path) {
		return false
	}
	for _, c := range auth.CompiledExcludePaths {
		if c.Matches(path) {
			return true
		}
	}
	return false
}

// isCanonicalAuthExcludePath rejects paths that could be normalised by an
// upstream/proxy and therefore must never be used to bypass authentication.
func isCanonicalAuthExcludePath(path string) bool {
	if path == "" || path[0] != '/' {
		return false
	}
	if strings.ContainsAny(path, "\\\x00") {
		return false
	}
	if strings.Contains(path, "//") {
		return false
	}
	if strings.ContainsAny(path, "?#") {
		return false
	}
	lower := strings.ToLower(path)
	for _, bad := range []string{"%2e", "%2f", "%5c"} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
