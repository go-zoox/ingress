package config

import (
	"fmt"
	"strings"

	"github.com/go-zoox/ingress/core/oauth2url"
)

// Auth configures Admin Console authentication.
type Auth struct {
	Type  string
	Basic AuthBasic
	OAuth AuthOAuth
}

type AuthBasic struct {
	Username string
	Password string
}

type AuthOAuth struct {
	Provider     string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
	// BaseURL overrides the provider base url (doreamon login site, auth0/okta tenant
	// domain). Empty means the provider default.
	BaseURL string
}

// EffectiveAuthType returns none (default), basic, or oauth.
func EffectiveAuthType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "none", "basic", "oauth":
		return strings.ToLower(strings.TrimSpace(t))
	default:
		return "none"
	}
}

func (a *Auth) Validate() error {
	if a == nil {
		return nil
	}
	switch EffectiveAuthType(a.Type) {
	case "none", "basic":
		return nil
	case "oauth":
		if strings.TrimSpace(a.OAuth.Provider) == "" {
			return fmt.Errorf("admin.auth.oauth.provider is required when auth.type is oauth")
		}
		if strings.TrimSpace(a.OAuth.ClientID) == "" {
			return fmt.Errorf("admin.auth.oauth.client_id is required when auth.type is oauth")
		}
		if strings.TrimSpace(a.OAuth.ClientSecret) == "" {
			return fmt.Errorf("admin.auth.oauth.client_secret is required when auth.type is oauth")
		}
		if err := oauth2url.Validate(a.OAuth.Provider, a.OAuth.BaseURL); err != nil {
			return fmt.Errorf("admin.auth.oauth: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("admin.auth.type must be none, basic, or oauth")
	}
}
