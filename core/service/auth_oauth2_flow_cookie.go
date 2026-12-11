package service

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-zoox/logger"
	"github.com/go-zoox/zoox"
)

const (
	// oauth2FlowCookie carries the state -> originalURL map in its own small
	// cookie. Keeping it out of the shared session cookie means a large/pending
	// login state cannot push the session past the browser's ~4096 byte limit,
	// and a trimmed session does not lose in-flight logins.
	oauth2FlowCookie = "ingress_oauth2_flow"

	// oauth2FlowCookieMaxAge bounds how long an in-flight login is remembered.
	// A callback that takes longer than this is stale anyway (authorization codes
	// are short-lived), and a short TTL keeps the cookie from accumulating.
	oauth2FlowCookieMaxAge = 300

	// defaultOAuth2SessionMaxBytes is the session cookie budget (name + value)
	// used when auth.oauth2.cookies.max_bytes is unset. Leaves ~500 bytes of
	// headroom under the ~4096 byte browser limit for path/attributes and any
	// value growth between the trim and the actual Set-Cookie.
	defaultOAuth2SessionMaxBytes = 3584
)

// oauth2FlowCookieEnabled reports whether the flow table lives in its own cookie.
// An unset value means enabled.
func oauth2FlowCookieEnabled(cfg *OAuth2Auth) bool {
	enabled := cfg.Cookies.FlowCookie
	return enabled == nil || *enabled
}

func oauth2SessionMaxBytes(cfg *OAuth2Auth) int {
	maxBytes := cfg.Cookies.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultOAuth2SessionMaxBytes
	}
	return maxBytes
}

// pruneOAuth2FlowCookie bounded the flow list stored in the flow cookie by entry
// count and JSON size, evicting the oldest entries first.
func pruneOAuth2FlowCookie(flows []oauth2Flow) []oauth2Flow {
	for len(flows) > 1 && (len(flows) > maxOAuth2Flows || oauth2FlowsSize(flows) > maxOAuth2FlowsBytes) {
		flows = flows[1:]
	}
	if len(flows) == 1 && oauth2FlowsSize(flows) > maxOAuth2FlowsBytes {
		// A single over-long entry cannot be pruned further; drop the redirect URL
		// rather than emit an oversized cookie.
		flows[0].Redirect = "/"
	}
	return flows
}

func writeOAuth2FlowCookie(ctx *zoox.Context, flows []oauth2Flow) {
	flows = pruneOAuth2FlowCookie(flows)
	if len(flows) == 0 {
		clearOAuth2FlowCookie(ctx)
		return
	}

	b, err := json.Marshal(flows)
	if err != nil {
		clearOAuth2FlowCookie(ctx)
		return
	}
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     oauth2FlowCookie,
		Value:    base64.RawURLEncoding.EncodeToString(b),
		Path:     "/",
		MaxAge:   oauth2FlowCookieMaxAge,
		HttpOnly: true,
		Secure:   requestScheme(ctx.Request) == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func clearOAuth2FlowCookie(ctx *zoox.Context) {
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     oauth2FlowCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   requestScheme(ctx.Request) == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func readOAuth2FlowCookie(ctx *zoox.Context) []oauth2Flow {
	c, err := ctx.Request.Cookie(oauth2FlowCookie)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		// Tolerate a padded value written by a future/other implementation.
		raw, err = base64.URLEncoding.DecodeString(c.Value)
		if err != nil {
			return nil
		}
	}
	var flows []oauth2Flow
	if err := json.Unmarshal(raw, &flows); err != nil {
		return nil
	}
	// The flow cookie is client-controlled (unlike the encrypted session), so a
	// redirect read from it must never leave this origin: only relative paths are
	// accepted, protecting the post-login redirect from becoming an open redirect.
	for i := range flows {
		flows[i].Redirect = sanitizeOAuth2FlowRedirect(flows[i].Redirect)
	}
	return flows
}

// clampOAuth2FlowRedirect keeps a same-origin relative form (path + query) for the
// flow cookie. The caller passes the absolute request URL; storing only the path
// means the cookie never carries a host, so a tampered cookie can only redirect
// within this site.
func clampOAuth2FlowRedirect(raw string) string {
	raw = clampOAuth2RedirectURL(raw)
	if u, err := url.Parse(raw); err == nil && (u.Scheme != "" || u.Host != "") {
		rel := u.EscapedPath()
		if rel == "" {
			rel = "/"
		}
		if u.RawQuery != "" {
			rel += "?" + u.RawQuery
		}
		raw = rel
	}
	return sanitizeOAuth2FlowRedirect(raw)
}

// sanitizeOAuth2FlowRedirect accepts only same-origin relative paths. Absolute
// URLs, protocol-relative ("//host") and backslash tricks fall back to "/".
func sanitizeOAuth2FlowRedirect(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	if strings.Contains(raw, "\\") || strings.Contains(raw, "\n") || strings.Contains(raw, "\r") {
		return "/"
	}
	return raw
}

// readOAuth2FlowsFromCookieOrSession resolves the in-flight flow list. The flow
// cookie is authoritative when enabled; the legacy session map is read as a
// fallback for flows started before the upgrade (rolling deployments).
func readOAuth2FlowsFromCookieOrSession(ctx *zoox.Context, cfg *OAuth2Auth) ([]oauth2Flow, bool) {
	if oauth2FlowCookieEnabled(cfg) {
		if flows := readOAuth2FlowCookie(ctx); len(flows) > 0 {
			return flows, true
		}
	}
	flows := readOAuth2Flows(ctx)
	return flows, len(flows) > 0 || ctx.Session().Get(sessOAuth2Flows) != ""
}

func removeOAuth2Flow(flows []oauth2Flow, state string) []oauth2Flow {
	remaining := flows[:0]
	for _, flow := range flows {
		if flow.State != state {
			remaining = append(remaining, flow)
		}
	}
	return remaining
}

// estimateOAuth2SessionCookieBytes estimates the size of the gateway session
// cookie as it will be sent (base64 of the encrypted JSON payload). Only the
// OAuth2 keys this service writes are counted; the session package also stores a
// short timestamp, accounted for with a fixed placeholder length.
func estimateOAuth2SessionCookieBytes(ctx *zoox.Context) int {
	data := map[string]string{
		// "timestamp" is written by the session package on flush; its JSON value is
		// a fixed-width RFC3339Nano string.
		"timestamp": "2026-01-01T00:00:00.000000000Z",
	}
	for _, key := range []string{
		sessOAuth2User,
		sessOAuth2Flows,
		sessOAuth2Bounce,
		sessOAuth2Token,
		sessOAuth2State,
		sessOAuth2Redirect,
	} {
		if v := ctx.Session().Get(key); v != "" {
			data[key] = v
		}
	}

	raw, err := json.Marshal(data)
	if err != nil {
		return 0
	}
	name := strings.TrimSpace(ctx.App.Config.Session.Key)
	if name == "" {
		name = "gsession"
	}
	// name + "=" + value, plus a conservative allowance for attributes.
	return len(name) + 1 + base64.StdEncoding.EncodedLen(len(raw)) + 256
}

// enforceOAuth2SessionCookieBudget trims the OAuth2 session payload when the
// estimated cookie exceeds the configured budget. It is advisory and never
// breaks a login: the user identity is only reduced to id/username, and the
// flow list only to its newest entry (the current login).
func enforceOAuth2SessionCookieBudget(ctx *zoox.Context, cfg *OAuth2Auth) {
	maxBytes := oauth2SessionMaxBytes(cfg)
	if estimateOAuth2SessionCookieBytes(ctx) <= maxBytes {
		return
	}

	trimmed := false

	// 1. Keep only the newest in-flight flow.
	flows := readOAuth2Flows(ctx)
	if len(flows) > 1 {
		writeOAuth2Flows(ctx, flows[len(flows)-1:])
		trimmed = true
	}

	// 2. Keep only the identity fields the gateway itself needs.
	if estimateOAuth2SessionCookieBytes(ctx) > maxBytes {
		if raw := ctx.Session().Get(sessOAuth2User); raw != "" {
			if minimal := minimalOAuth2SessionUserJSON(raw); minimal != "" && minimal != raw {
				ctx.Session().Set(sessOAuth2User, minimal)
				trimmed = true
			}
		}
	}

	if !trimmed {
		logger.Warnf("auth.oauth2.session_cookie_budget host=%s max_bytes=%d estimated_bytes=%d action=none (payload cannot be reduced further)",
			ctx.Host(), maxBytes, estimateOAuth2SessionCookieBytes(ctx))
		return
	}

	recordOAuth2SessionTrimmed()
	logger.Warnf("auth.oauth2.metric name=oauth2_session_trimmed_total value=1 host=%s max_bytes=%d estimated_bytes=%d",
		ctx.Host(), maxBytes, estimateOAuth2SessionCookieBytes(ctx))
}

func minimalOAuth2SessionUserJSON(raw string) string {
	var user oauth2SessionUser
	if err := json.Unmarshal([]byte(raw), &user); err != nil {
		return ""
	}
	b, err := json.Marshal(oauth2SessionUser{ID: user.ID, Username: user.Username})
	if err != nil {
		return ""
	}
	return string(b)
}
