package core

import (
	"net/http"

	"github.com/go-zoox/ingress/core/security"
	"github.com/go-zoox/zoox"
)

// writeOAuth2APIUnauthorized answers an unauthenticated API/XHR request with
// 401 JSON instead of a 302 to the identity provider.
//
// A fetch()/XHR silently follows the 302: it ends up on the HTML login page
// (or fails with a cross-origin error) while the single-page app keeps
// running and retrying its API calls. Every retry minted a new OAuth state and
// another /authorize request — the "authorization loop" incident. API callers
// get a JSON 401 they can act on (the admin console redirects the whole page
// to the login flow), while browser navigations are still redirected by
// service.ValidateOAuth2 / ValidateOIDCSession.
func (c *core) writeOAuth2APIUnauthorized(ctx *zoox.Context, secProf *security.Profile, detail ErrorPageDetail) {
	applySecurityHeaders(ctx, secProf)
	ctx.SetHeader("Cache-Control", "no-store")
	body := ingressErrorPageJSON(
		http.StatusUnauthorized,
		"Unauthorized",
		"authentication required",
		false,
		detail.Hostname,
		detail.Path,
		detail.Method,
		"oauth2",
	)
	ctx.SetHeader("Content-Type", errorPageContentTypeJSON)
	ctx.String(http.StatusUnauthorized, body)
}
