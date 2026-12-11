package core

import (
	"net/http"

	"github.com/go-zoox/ingress/core/security"
	"github.com/go-zoox/ingress/core/service"
	"github.com/go-zoox/zoox"
)

const (
	oauth2LoopBreakerTitle    = "SSO 登录未能建立会话"
	oauth2LoopBreakerSubtitle = "SSO 未能建立会话：网关已在本次失败后自动清理登录状态并重试一次，仍未成功。请稍后重试；若持续出现，请联系管理员检查 SSO 登录配置。"
)

// writeOAuth2LoopBreakerPage answers a second breaker trip with a 401 HTML (or
// JSON, for API clients) error page. The first trip is answered with a 302
// recovery instead (see OAuth2AuthRecoverHeader), so this page is only reached
// after the automatic retry also failed. It reuses the regular ingress error-page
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
