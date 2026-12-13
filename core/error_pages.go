package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/go-zoox/ingress/core/security"
	"github.com/go-zoox/proxy"
	"github.com/go-zoox/zoox"
	"github.com/go-zoox/zoox/middleware"
)

// Supported configurable HTML error page status codes.
var supportedErrorPageStatuses = []int{
	http.StatusUnauthorized,
	http.StatusForbidden,
	http.StatusNotFound,
	http.StatusInternalServerError,
	http.StatusBadGateway,
	http.StatusServiceUnavailable,
	http.StatusGatewayTimeout,
}

const (
	errorPageTypeBuiltin = "builtin"
	errorPageTypeFile    = "file"
	errorPageTypeInline  = "inline"
)

// ErrorPages configures built-in and custom HTML responses for common HTTP errors.
type ErrorPages struct {
	Pages map[string]ErrorPageSpec `config:"pages"`
}

// ErrorPageSpec selects a built-in template or custom HTML for one status code.
type ErrorPageSpec struct {
	// Type: builtin (default), file, or inline.
	Type string `config:"type,default=builtin"`
	// File is a path to an HTML document (relative to ingress.yaml when not absolute).
	File string `config:"file"`
	// Body is inline HTML when type is inline.
	Body string `config:"body"`
	// Title overrides the built-in heading when type is builtin.
	Title string `config:"title"`
	// Subtitle overrides the built-in message when type is builtin.
	Subtitle string `config:"subtitle"`
}

// ErrorPageDetail optional request context for verbose built-in pages.
type ErrorPageDetail struct {
	Hostname string
	Path     string
	Method   string
	Reason   string
}

type compiledErrorPage struct {
	status   int
	pageType string
	body     string
	title    string
	subtitle string
}

type compiledErrorPages struct {
	byStatus map[int]*compiledErrorPage
}

func compileErrorPages(cfg *Config) (*compiledErrorPages, error) {
	out := &compiledErrorPages{byStatus: make(map[int]*compiledErrorPage)}
	overrides := map[int]ErrorPageSpec{}
	if cfg != nil && cfg.ErrorPages.Pages != nil {
		for codeStr, spec := range cfg.ErrorPages.Pages {
			code, err := parseErrorPageStatus(codeStr)
			if err != nil {
				return nil, fmt.Errorf("error_pages.pages[%q]: %w", codeStr, err)
			}
			overrides[code] = spec
		}
	}

	for _, status := range supportedErrorPageStatuses {
		spec, ok := overrides[status]
		if !ok {
			title, subtitle := builtinErrorPageCopy(status)
			out.byStatus[status] = &compiledErrorPage{
				status:   status,
				pageType: errorPageTypeBuiltin,
				title:    title,
				subtitle: subtitle,
			}
			continue
		}

		pageType := strings.ToLower(strings.TrimSpace(spec.Type))
		if pageType == "" {
			pageType = errorPageTypeBuiltin
		}
		switch pageType {
		case errorPageTypeBuiltin:
			title, subtitle := builtinErrorPageCopy(status)
			if t := strings.TrimSpace(spec.Title); t != "" {
				title = t
			}
			if s := strings.TrimSpace(spec.Subtitle); s != "" {
				subtitle = s
			}
			out.byStatus[status] = &compiledErrorPage{
				status:   status,
				pageType: errorPageTypeBuiltin,
				title:    title,
				subtitle: subtitle,
			}
		case errorPageTypeFile:
			path := strings.TrimSpace(spec.File)
			if path == "" {
				return nil, fmt.Errorf("error_pages.pages[%d].file is required when type is file", status)
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("error_pages.pages[%d].file: %w", status, err)
			}
			out.byStatus[status] = &compiledErrorPage{
				status:   status,
				pageType: errorPageTypeFile,
				body:     string(content),
			}
		case errorPageTypeInline:
			body := spec.Body
			if strings.TrimSpace(body) == "" {
				return nil, fmt.Errorf("error_pages.pages[%d].body is required when type is inline", status)
			}
			out.byStatus[status] = &compiledErrorPage{
				status:   status,
				pageType: errorPageTypeInline,
				body:     body,
			}
		default:
			return nil, fmt.Errorf("error_pages.pages[%d].type %q is invalid (builtin, file, inline)", status, spec.Type)
		}
	}

	return out, nil
}

func parseErrorPageStatus(codeStr string) (int, error) {
	codeStr = strings.TrimSpace(codeStr)
	if codeStr == "" {
		return 0, fmt.Errorf("status code is required")
	}
	code, err := strconv.Atoi(codeStr)
	if err != nil {
		return 0, fmt.Errorf("invalid status code %q", codeStr)
	}
	for _, allowed := range supportedErrorPageStatuses {
		if code == allowed {
			return code, nil
		}
	}
	return 0, fmt.Errorf("unsupported status code %d (allowed: 401, 403, 404, 500, 502, 503, 504)", code)
}

func validateErrorPages(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	for codeStr, spec := range cfg.ErrorPages.Pages {
		code, err := parseErrorPageStatus(codeStr)
		if err != nil {
			return fmt.Errorf("error_pages.pages[%q]: %w", codeStr, err)
		}
		pageType := strings.ToLower(strings.TrimSpace(spec.Type))
		if pageType == "" {
			pageType = errorPageTypeBuiltin
		}
		switch pageType {
		case errorPageTypeBuiltin:
		case errorPageTypeFile:
			if strings.TrimSpace(spec.File) == "" {
				return fmt.Errorf("error_pages.pages[%d].file is required when type is file", code)
			}
		case errorPageTypeInline:
			if strings.TrimSpace(spec.Body) == "" {
				return fmt.Errorf("error_pages.pages[%d].body is required when type is inline", code)
			}
		default:
			return fmt.Errorf("error_pages.pages[%d].type %q is invalid", code, spec.Type)
		}
		if strings.TrimSpace(spec.File) != "" && strings.TrimSpace(spec.Body) != "" && pageType != errorPageTypeFile {
			return fmt.Errorf("error_pages.pages[%d]: set either file or body, not both", code)
		}
	}
	return nil
}

func resolveErrorPagePaths(cfg *Config, base string) {
	if cfg == nil {
		return
	}
	for codeStr, spec := range cfg.ErrorPages.Pages {
		if strings.TrimSpace(spec.File) == "" {
			continue
		}
		spec.File = resolveConfigFilePath(base, spec.File)
		cfg.ErrorPages.Pages[codeStr] = spec
	}
}

func (p *compiledErrorPages) Render(status int, exposeDetails bool, detail ErrorPageDetail) string {
	body, _ := p.RenderWithNegotiation(status, exposeDetails, detail, false)
	return body
}

func (p *compiledErrorPages) RenderWithNegotiation(status int, exposeDetails bool, detail ErrorPageDetail, asJSON bool) (body, contentType string) {
	if !asJSON {
		return p.renderHTML(status, exposeDetails, detail), errorPageContentTypeHTML
	}
	return p.renderJSON(status, exposeDetails, detail), errorPageContentTypeJSON
}

func (p *compiledErrorPages) renderHTML(status int, exposeDetails bool, detail ErrorPageDetail) string {
	page := p.byStatus[status]
	if page == nil {
		title, subtitle := builtinErrorPageCopy(status)
		return ingressErrorPageHTML(status, title, subtitle, exposeDetails, detail.Hostname, detail.Path, detail.Method, detail.Reason, "")
	}
	switch page.pageType {
	case errorPageTypeFile, errorPageTypeInline:
		return page.body
	default:
		host, path, method, reason := detail.Hostname, detail.Path, detail.Method, detail.Reason
		if !exposeDetails {
			host, path, method, reason = "", "", "", ""
		}
		return ingressErrorPageHTML(status, page.title, page.subtitle, exposeDetails, host, path, method, reason, "")
	}
}

func (p *compiledErrorPages) renderJSON(status int, exposeDetails bool, detail ErrorPageDetail) string {
	page := p.byStatus[status]
	if page != nil {
		switch page.pageType {
		case errorPageTypeInline:
			if inlineBodyLooksLikeJSON(page.body) {
				return page.body
			}
		case errorPageTypeFile:
			return p.renderBuiltinJSON(status, exposeDetails, detail, "", "")
		}
	}

	title, subtitle := builtinErrorPageCopy(status)
	if page != nil && page.pageType == errorPageTypeBuiltin {
		title, subtitle = page.title, page.subtitle
	}
	return p.renderBuiltinJSON(status, exposeDetails, detail, title, subtitle)
}

func (p *compiledErrorPages) renderBuiltinJSON(status int, exposeDetails bool, detail ErrorPageDetail, title, subtitle string) string {
	if title == "" || subtitle == "" {
		title, subtitle = builtinErrorPageCopy(status)
	}
	host, path, method, reason := detail.Hostname, detail.Path, detail.Method, detail.Reason
	if !exposeDetails {
		host, path, method, reason = "", "", "", ""
	}
	return ingressErrorPageJSON(status, title, subtitle, exposeDetails, host, path, method, reason)
}

func (c *core) writeErrorPage(ctx *zoox.Context, status int, secProf *security.Profile, detail ErrorPageDetail) {
	applySecurityHeaders(ctx, secProf)
	asJSON := requestPrefersJSON(ctx.Request)
	body, contentType := c.errorPages.RenderWithNegotiation(status, c.cfg.ErrorPageExposeDetails, detail, asJSON)
	ctx.SetHeader("Content-Type", contentType)
	if asJSON {
		ctx.String(status, body)
		return
	}
	ctx.HTML(status, body)
}

func (c *core) fillProxyErrorPages(cfg *middleware.ProxyConfig, req *http.Request, detail ErrorPageDetail) {
	if c.errorPages == nil {
		return
	}
	safe := ErrorPageDetail{}
	if c.cfg.ErrorPageExposeDetails {
		safe = detail
	}
	asJSON := requestPrefersJSON(req)
	render := func(status int) string {
		body, _ := c.errorPages.RenderWithNegotiation(status, c.cfg.ErrorPageExposeDetails, safe, asJSON)
		return body
	}
	cfg.ErrorPages.NotFound = render(http.StatusNotFound)
	cfg.ErrorPages.InternalServiceError = render(http.StatusInternalServerError)
	cfg.ErrorPages.BadGateway = render(http.StatusBadGateway)
	cfg.ErrorPages.ServiceUnavailable = render(http.StatusServiceUnavailable)
	cfg.ErrorPages.GatewayTimeout = render(http.StatusGatewayTimeout)
}

// ingressProxy mirrors zoox middleware.Proxy but sets Content-Type for negotiated JSON error bodies.
func (c *core) ingressProxy(fn func(ctx *zoox.Context, cfg *middleware.ProxyConfig) (next, stop bool, err error)) zoox.Middleware {
	return func(ctx *zoox.Context) {
		var cfg middleware.ProxyConfig
		next, stop, err := fn(ctx, &cfg)
		if err != nil {
			ctx.Logger.Errorf("[middleware.proxy] proxy error: %#v", err)
			if v, ok := err.(*proxy.HTTPError); ok {
				body := v.Error()
				switch v.Status() {
				case http.StatusNotFound:
					if cfg.ErrorPages.NotFound != "" {
						body = cfg.ErrorPages.NotFound
					}
				case http.StatusInternalServerError:
					if cfg.ErrorPages.InternalServiceError != "" {
						body = cfg.ErrorPages.InternalServiceError
					}
				case http.StatusBadGateway:
					if cfg.ErrorPages.BadGateway != "" {
						body = cfg.ErrorPages.BadGateway
					}
				case http.StatusServiceUnavailable:
					if cfg.ErrorPages.ServiceUnavailable != "" {
						body = cfg.ErrorPages.ServiceUnavailable
					}
				case http.StatusGatewayTimeout:
					if cfg.ErrorPages.GatewayTimeout != "" {
						body = cfg.ErrorPages.GatewayTimeout
					}
				}
				c.writeProxyErrorResponse(ctx, v.Status(), body)
			} else {
				body := err.Error()
				if cfg.ErrorPages.InternalServiceError != "" {
					body = cfg.ErrorPages.InternalServiceError
				}
				c.writeProxyErrorResponse(ctx, http.StatusInternalServerError, body)
			}
			return
		}

		if stop {
			return
		}

		if next {
			ctx.Next()
			return
		}

		// Upstream failures are retried once when nothing has reached the client
		// yet (see core/proxy_retry.go); the original OnError handler set by the
		// service branch renders the error page and logs the final failure.
		state := &proxyRunState{Attempt: 1}
		ctx.Request = withProxyRunState(ctx.Request, state)
		c.serveUpstreamProxyWithRetry(ctx, &cfg.Config)
	}
}

func (c *core) writeProxyErrorResponse(ctx *zoox.Context, status int, body string) {
	if requestPrefersJSON(ctx.Request) {
		ctx.SetHeader("Content-Type", errorPageContentTypeJSON)
		ctx.String(status, body)
		return
	}
	ctx.HTML(status, body)
}

// proxyRuntimeErrorStatus maps a go-zoox/proxy runtime failure to the closest
// ingress error status.
//
// go-zoox/proxy reports transport failures through OnError; without a handler it
// writes a bare text body ("Service Unavailable" on connection refused, 502
// otherwise). Mapping the error to an HTTP status lets ingress render the same
// configured error page it uses for routing and DNS failures, instead of leaking
// a plain-text body.
func proxyRuntimeErrorStatus(err error) int {
	if err == nil {
		return http.StatusBadGateway
	}

	// Errors explicitly raised through proxy.HTTPError already carry a status.
	var httpErr *proxy.HTTPError
	if errors.As(err, &httpErr) {
		if status := httpErr.Status(); status >= 400 && status <= 599 {
			return status
		}
	}

	// Upstream name resolution at dial time: a name that does not exist is a
	// routing miss (404), a transient resolver failure means the service is
	// currently unavailable (503). Mirrors the CheckDNS handling in build().
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsNotFound {
			return http.StatusNotFound
		}
		return http.StatusServiceUnavailable
	}

	// Nothing is listening on the upstream port (or the upstream refused the
	// connection): the service is down or restarting -> 503.
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(strings.ToLower(err.Error()), "connection refused") {
		return http.StatusServiceUnavailable
	}

	// The upstream did not answer within the configured deadline.
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return http.StatusGatewayTimeout
	}

	// Everything else (broken TLS handshake, truncated response, unsupported
	// scheme, plugin error, ...) is a bad gateway.
	return http.StatusBadGateway
}

// proxyErrorIgnorable reports transport errors that must not be turned into an
// ingress error page nor counted as an upstream failure: the client went away
// (SSE / streaming disconnect, browser navigation, canceled request), so the
// error says nothing about the upstream.
func proxyErrorIgnorable(err error) bool {
	return errors.Is(err, context.Canceled)
}

func shouldUseWAFErrorPage(status int, contentType, body string) bool {
	if status != http.StatusForbidden {
		return false
	}
	if strings.TrimSpace(contentType) != "text/plain; charset=utf-8" {
		return false
	}
	return strings.TrimSpace(body) == "Forbidden"
}

func builtinErrorPageCopy(status int) (title, subtitle string) {
	switch status {
	case http.StatusUnauthorized:
		return "Unauthorized", "Authentication is required to access this resource."
	case http.StatusForbidden:
		return "Forbidden", "You do not have permission to access this resource."
	case http.StatusNotFound:
		return "Not Found", "The requested resource could not be found."
	case http.StatusInternalServerError:
		return "Internal Server Error", "An unexpected error occurred. Please try again later."
	case http.StatusBadGateway:
		return "Bad Gateway", "The upstream server returned an invalid response."
	case http.StatusServiceUnavailable:
		return "Service Unavailable", "The service is temporarily unavailable. Please try again later."
	case http.StatusGatewayTimeout:
		return "Gateway Timeout", "The upstream server did not respond in time."
	default:
		return "Error", "An error occurred while processing your request."
	}
}
