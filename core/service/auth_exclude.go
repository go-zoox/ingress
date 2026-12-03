package service

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// AuthExcludePath is one entry of auth.exclude_paths.
//
// It accepts two YAML shapes:
//
//   - /healthz                        # match_type inferred (auto)
//   - match: /assets/
//     match_type: prefix
type AuthExcludePath struct {
	Match     string `config:"match"`
	MatchType string `config:"match_type"`
}

// UnmarshalYAML supports the scalar shorthand and the {match, match_type} mapping.
func (e *AuthExcludePath) UnmarshalYAML(value *yaml.Node) error {
	if value == nil || value.Kind == yaml.ScalarNode && strings.TrimSpace(value.Value) == "" {
		*e = AuthExcludePath{}
		return nil
	}

	switch value.Kind {
	case yaml.ScalarNode:
		*e = AuthExcludePath{Match: strings.TrimSpace(value.Value)}
		return nil
	case yaml.MappingNode:
		var raw struct {
			Match     string `yaml:"match"`
			MatchType string `yaml:"match_type"`
		}
		if err := value.Decode(&raw); err != nil {
			return err
		}
		*e = AuthExcludePath{
			Match:     strings.TrimSpace(raw.Match),
			MatchType: strings.ToLower(strings.TrimSpace(raw.MatchType)),
		}
		return nil
	default:
		return &yaml.TypeError{Errors: []string{"auth.exclude_paths entries must be a string or a {match, match_type} mapping"}}
	}
}

// AuthExcludePathCompiled is the compiled form of an AuthExcludePath. It is
// produced at prepare/validate time and must not be set from YAML.
type AuthExcludePathCompiled struct {
	Match     string
	MatchType string
	// Exact is the path for match_type exact.
	Exact string
	// Prefix is the path prefix for match_type prefix.
	Prefix string
	// Re is the compiled pattern for match_type regex.
	Re *regexp.Regexp
}

// Matches reports whether the compiled entry matches path.
func (c AuthExcludePathCompiled) Matches(path string) bool {
	switch c.MatchType {
	case "exact":
		return path == c.Exact
	case "prefix":
		return strings.HasPrefix(path, c.Prefix)
	case "regex":
		return c.Re != nil && c.Re.MatchString(path)
	default:
		return false
	}
}

// CallbackPaths returns the auth callback paths that must never be excluded from
// authentication: the default OAuth2 callback plus any path derived from an
// OAuth2/OIDC redirect_url.
func (a *Auth) CallbackPaths() []string {
	out := []string{oauth2CallbackPath}
	seen := map[string]struct{}{oauth2CallbackPath: {}}
	add := func(raw string) {
		path := callbackPathFromURL(raw)
		if path == "" {
			return
		}
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}

	// Include both providers regardless of the selected type so a later type
	// switch does not silently break the callback.
	add(a.OAuth2.RedirectURL)
	add(a.OIDC.RedirectURL)
	return out
}

func callbackPathFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	path := strings.TrimSpace(u.Path)
	if path == "" || path == "/" {
		return oauth2CallbackPath
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

// authExcludePathCompiledJSON is the JSON shape used when a compiled exclude
// entry is cached together with the host matcher (e.g. Redis-backed ctx.Cache).
// regexp.Regexp is not JSON-serialisable by itself, so the pattern is carried as
// a string and recompiled on decode.
type authExcludePathCompiledJSON struct {
	Match     string `json:"match"`
	MatchType string `json:"match_type"`
	Exact     string `json:"exact,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	Pattern   string `json:"pattern,omitempty"`
}

// MarshalJSON preserves the compiled regexp across matcher-cache round-trips.
func (c AuthExcludePathCompiled) MarshalJSON() ([]byte, error) {
	pattern := ""
	if c.Re != nil {
		pattern = c.Re.String()
	}
	return json.Marshal(authExcludePathCompiledJSON{
		Match:     c.Match,
		MatchType: c.MatchType,
		Exact:     c.Exact,
		Prefix:    c.Prefix,
		Pattern:   pattern,
	})
}

// UnmarshalJSON restores the compiled regexp (if any) from the cached pattern.
func (c *AuthExcludePathCompiled) UnmarshalJSON(data []byte) error {
	var raw authExcludePathCompiledJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*c = AuthExcludePathCompiled{
		Match:     raw.Match,
		MatchType: raw.MatchType,
		Exact:     raw.Exact,
		Prefix:    raw.Prefix,
	}
	if raw.Pattern != "" {
		re, err := regexp.Compile(raw.Pattern)
		if err != nil {
			return err
		}
		c.Re = re
	}
	return nil
}
