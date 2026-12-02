// Package oauth2url validates and normalizes the configurable base url (login site /
// tenant domain) of the oauth2 providers that support one.
//
// It exists so the routing auth config (`auth.oauth2.base_url`) and the admin console
// auth config (`admin.auth.oauth.base_url`) share exactly one rule set, and so the same
// rules are enforced at startup (fail fast) instead of at the first login attempt.
package oauth2url

import (
	"fmt"
	"net/url"
	"strings"
)

// DefaultDoreamonBaseURL is the doreamon (哆啦A梦) login site used when base_url is unset.
const DefaultDoreamonBaseURL = "https://login.zcorky.com"

// Supports reports whether the provider understands a configurable base url.
func Supports(provider string) bool {
	switch normalize(provider) {
	case "doreamon", "auth0", "okta":
		return true
	}
	return false
}

// Required reports whether the provider cannot work without an explicit base url.
//
// doreamon has a well known default login site, auth0/okta are tenant domains, so
// leaving their base url empty would build relative urls such as "/authorize".
func Required(provider string) bool {
	switch normalize(provider) {
	case "auth0", "okta":
		return true
	}
	return false
}

// Normalize trims and validates a base url, returning it without a trailing slash.
// An empty input is valid and returns "" (the provider default applies).
func Normalize(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("base url %q is not a valid url", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("base url %q: scheme must be http or https", raw)
	}
	if u.Host == "" {
		return "", fmt.Errorf("base url %q: host is required", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("base url %q: query or fragment is not allowed", raw)
	}
	if u.User != nil {
		return "", fmt.Errorf("base url %q: user info is not allowed", raw)
	}

	return strings.TrimRight(u.String(), "/"), nil
}

// Effective returns the base url handed to the oauth2 client for the provider:
// normalized when set, "" when unset (the provider default applies).
func Effective(provider, raw string) string {
	v, err := Normalize(raw)
	if err != nil {
		return strings.TrimRight(strings.TrimSpace(raw), "/")
	}
	return v
}

// Validate checks the provider/base url combination:
//   - base_url is only accepted for providers that support it (doreamon, auth0, okta),
//   - the value, when set, must be an absolute http(s) url without query/fragment,
//   - auth0/okta must set it.
//
// It is called during config validation, so a bad value breaks startup/reload instead
// of sending users to a nonexistent login page.
func Validate(provider, raw string) error {
	provider = normalize(provider)
	if provider == "" {
		return nil
	}

	if !Supports(provider) {
		if strings.TrimSpace(raw) != "" {
			return fmt.Errorf("base_url is not supported by provider %q (supported: doreamon, auth0, okta)", provider)
		}
		return nil
	}

	if _, err := Normalize(raw); err != nil {
		return err
	}

	if Required(provider) && strings.TrimSpace(raw) == "" {
		return fmt.Errorf("base_url is required by provider %q", provider)
	}

	return nil
}

func normalize(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}
