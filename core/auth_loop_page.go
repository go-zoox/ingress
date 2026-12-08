package core

import (
	"net/http"

	"github.com/go-zoox/ingress/core/security"
	"github.com/go-zoox/ingress/core/service"
	"github.com/go-zoox/zoox"
)

const (
	oauth2LoopBreakerTitle    = "SSO 登录未能建立会话"
	oauth2LoopBreakerSubtitle = "SSO 未能建立会话（OAuth2 授权循环已熔断），请清除本站 cookie 后重试或联系管理员。"
)

// writeOAuth2LoopBreakerPage answers a refused authorize redirect with a 401 HTML
// (or JSON, for API clients) error page. It reuses the regular ingress error-page
// renderer/copy so custom error_pages styling still applies where possible.
func (c *core) writeOAuth2LoopBreakerPage(ctx *zoox.Context, secProf *security.Profile, detail ErrorPageDetail, loopErr *service.OAuth2LoopBreakerError) {
	applySecurityHeaders(ctx, secProf)

	reason := ""
	if loopErr != nil {
		reason = loopErr.Error()
	}

	if requestPrefersJSON(ctx.Request) {
		body := ingressErrorPageJSON(http.StatusUnauthorized, oauth2LoopBreakerTitle, oauth2LoopBreakerSubtitle, c.cfg.ErrorPageExposeDetails, detail.Hostname, detail.Path, detail.Method, reason)
		ctx.SetHeader("Content-Type", errorPageContentTypeJSON)
		ctx.String(http.StatusUnauthorized, body)
		return
	}

	body := ingressErrorPageHTML(http.StatusUnauthorized, oauth2LoopBreakerTitle, oauth2LoopBreakerSubtitle, c.cfg.ErrorPageExposeDetails, detail.Hostname, detail.Path, detail.Method, reason, "auth")
	ctx.SetHeader("Content-Type", errorPageContentTypeHTML)
	ctx.HTML(http.StatusUnauthorized, body)
}
