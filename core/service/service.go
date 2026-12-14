package service

type Service struct {
	Name string `config:"name"`
	Port int64  `config:"port"`
	// Protocol is http or https; omit for http (config default=http).
	Protocol string `config:"protocol,default=http"`
	// Mode is internal (default) or external (upstream Host defaults to service.name). Preferred
	// over backend.mode when using backend.service; ignored when read from a non-service backend.
	Mode string `config:"mode"`
	// StripPrefix, when true on paths[].backend.service, removes the matched paths[].path prefix
	// before forwarding (expanded to request.path.rewrites at load time). Not valid on rule-level
	// or fallback backends.
	StripPrefix bool `config:"strip_prefix"`
	//
	Request  Request  `config:"request"`
	Response Response `config:"response"`
	//
	Auth Auth `config:"auth"`
	//
	HealthCheck HealthCheck `config:"health_check"`
	//
	Maintenance Maintenance `config:"maintenance"`
}

type Request struct {
	Host    RequestHost       `config:"host"`
	Path    RequestPath       `config:"path"`
	Headers map[string]string `config:"headers"`
	// RemoveHeaders lists request header names to delete just before the request
	// is forwarded upstream. Names are case-insensitive. It runs after
	// Request.Headers is applied and after the proxy synthesises X-Real-IP and
	// X-Forwarded-*, so it is the only way to keep those headers away from the
	// upstream. The canonicalised form lives in RemoveHeadersCompiled.
	RemoveHeaders []string          `config:"headers_remove"`
	Query         map[string]string `config:"query"`
	// Delay is the delay in milliseconds before sending the request
	Delay int64 `config:"delay"`
	// Timeout is the timeout in seconds for the request
	Timeout int64 `config:"timeout"`
	// RemoveHeadersCompiled is the canonicalised, case-insensitively
	// deduplicated form of RemoveHeaders, filled at prepare/validate time and
	// not part of the YAML schema.
	RemoveHeadersCompiled []string `config:"-"`
}

type HealthCheck struct {
	Enable bool `config:"enable"`

	//
	Method string  `config:"method,default=GET"`
	Path   string  `config:"path,default=/health"`
	Status []int64 `config:"status,default=[200]"`

	// ok means health check is ok, ignore real check
	Ok bool `config:"ok"`
}

type RequestHost struct {
	// Rewrite, when non-nil, forces Host rewrite on or off. When nil, effective mode
	// (service.mode or backend.mode) supplies defaults.
	Rewrite *bool `config:"rewrite"`
}

type RequestPath struct {
	Rewrites []string `config:"rewrites"`
}

type Response struct {
	Headers map[string]string `config:"headers"`
}

type Auth struct {
	// Enabled controls whether authentication is enforced.
	// nil (not set in config): auth is enabled iff Type is non-empty.
	// Explicit true: auth is enabled.
	// Explicit false: auth is disabled (preserves config for later toggle).
	Enabled *bool `config:"enabled"`

	Type string `config:"type"`

	// type: basic
	Basic BasicAuth `config:"basic"`

	// type: bearer
	Bearer BearerAuth `config:"bearer"`

	// type: jwt
	Secret string  `config:"secret"`
	JWT    JWTAuth `config:"jwt"`

	// type: oauth2
	OAuth2 OAuth2Auth `config:"oauth2"`

	// type: oidc
	OIDC OIDCAuth `config:"oidc"`

	// ExcludePaths lists request paths that skip authentication. Ordered, first
	// match wins. Entries are strings or {match, match_type}; match_type is
	// auto (default), exact, prefix, or regex. Only authentication is skipped:
	// runtime bans, rate limits, WAF, and maintenance still apply.
	ExcludePaths []AuthExcludePath `config:"exclude_paths"`
	// CompiledExcludePaths is the compiled form used at request time.
	CompiledExcludePaths []AuthExcludePathCompiled `config:"-"`
}

type BasicAuth struct {
	Users []BasicUser `config:"users"`
}

type BasicUser struct {
	Username string `config:"username"`
	Password string `config:"password"`
}

type BearerAuth struct {
	Tokens []string `config:"tokens"`
}

type JWTAuth struct {
	// Secret for HS256/384/512. When empty, auth.secret is used (legacy YAML).
	Secret string `config:"secret"`
	// PublicKey PEM for RS*/ES* algorithms.
	PublicKey string `config:"public_key"`
	Algorithm string `config:"algorithm,default=HS256"`
	Issuer    string `config:"issuer"`
	Audience  string `config:"audience"`
}

type OIDCAuth struct {
	// Provider enables redirect-based OIDC using built-in OAuth2 providers (github, google, …).
	Provider     string   `config:"provider"`
	ClientID     string   `config:"client_id"`
	ClientSecret string   `config:"client_secret"`
	RedirectURL  string   `config:"redirect_url"`
	Scopes       []string `config:"scopes"`
	// Issuer enables Bearer token validation via OIDC discovery + JWKS (API mode).
	Issuer   string `config:"issuer"`
	Audience string `config:"audience"`
}

type OAuth2Auth struct {
	Provider string `config:"provider"`
	// BaseURL overrides the provider base url (doreamon login site, auth0/okta tenant
	// domain). Empty means the provider default; doreamon falls back to
	// https://login.zcorky.com, auth0/okta require it.
	BaseURL      string        `config:"base_url"`
	ClientID     string        `config:"client_id"`
	ClientSecret string        `config:"client_secret"`
	RedirectURL  string        `config:"redirect_url"`
	Scopes       []string      `config:"scopes"`
	Connect      OAuth2Connect `config:"connect"`
	// LoopBreaker stops an endless OAuth2 authorize redirect loop (see docs/guide/authentication.md).
	LoopBreaker OAuth2LoopBreaker `config:"loop_breaker"`
	// Cookies controls the OAuth2 client-side cookie footprint (flow state and
	// the total session cookie size).
	Cookies OAuth2Cookies `config:"cookies"`
}

// OAuth2LoopBreaker bounds repeated "redirect to the identity provider" cycles
// for one browser. A browser that keeps being redirected without ever completing
// a callback (cookie dropped, replicas with mismatched secret_key, callback
// swallowed upstream, extension aborting navigations) is first recovered
// automatically (stale login state cleaned, one retry) and, if it still loops,
// answered with a 401 recovery page instead of redirecting forever.
type OAuth2LoopBreaker struct {
	// Enabled toggles the breaker. nil (unset) means enabled.
	Enabled *bool `config:"enabled"`
	// MaxRedirects is the number of authorize redirects (top-level browser
	// navigations only) allowed per window. The next navigation in the same window
	// is recovered/refused. Default 6.
	MaxRedirects int `config:"max_redirects,default=6"`
	// WindowSeconds is the sliding window length in seconds. Default 60.
	WindowSeconds int `config:"window_seconds,default=60"`
}

// OAuth2Cookies controls how much OAuth2 state is kept in browser cookies.
type OAuth2Cookies struct {
	// FlowCookie stores the state -> originalURL map in its own small cookie
	// ("ingress_oauth2_flow") instead of the shared session cookie. nil (unset)
	// means enabled; the legacy session flow map is still read as a fallback.
	FlowCookie *bool `config:"flow_cookie"`
	// MaxBytes is the session cookie budget (name + value) above which the OAuth2
	// session payload is trimmed. Default 3584, safe under the ~4096 browser limit.
	MaxBytes int `config:"max_bytes,default=3584"`
}

type OAuth2Connect struct {
	Enabled bool             `config:"enabled"`
	JWT     OAuth2ConnectJWT `config:"jwt"`
}

type OAuth2ConnectJWT struct {
	Secret    string `config:"secret"`
	Algorithm string `config:"algorithm,default=hs256"`
	ExpiresIn string `config:"expires_in,default=5m"`
}
