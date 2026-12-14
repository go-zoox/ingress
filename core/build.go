package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"os"
	pathlib "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-zoox/ingress/core/compression"
	"github.com/go-zoox/ingress/core/ratelimit"
	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/security"
	"github.com/go-zoox/ingress/core/service"
	"github.com/go-zoox/ingress/core/waf"
	"github.com/go-zoox/proxy"
	"github.com/go-zoox/zoox"
	"github.com/go-zoox/zoox/middleware"
)

func (c *core) build() error {
	// config
	c.app.Config.Port = int(c.cfg.Port)
	c.app.Config.HTTPSPort = int(c.cfg.HTTPS.Port)
	c.app.Config.EnableH2C = c.cfg.EnableH2C
	c.app.Config.EnableHTTP3 = c.cfg.HTTPS.EnableHTTP3
	c.app.Config.HTTP3Port = int(c.cfg.HTTPS.HTTP3Port)
	c.app.Config.HTTP3AltSvcMaxAge = int(c.cfg.HTTPS.HTTP3AltSvcMaxAge)

	// middlewares
	c.app.Use(func(ctx *zoox.Context) {
		if ctx.Path == c.ingressStatusPath {
			c.writeIngressStatus(ctx)
			return
		}

		if c.cfg.HealthCheck.Outer.Enable {
			if ctx.Path == c.cfg.HealthCheck.Outer.Path {
				if c.cfg.HealthCheck.Outer.Ok {
					ctx.String(http.StatusOK, "ok")
					return
				}
			}
		}

		ctx.Next()
	})

	// services (core plugin)
	c.app.Use(c.ingressProxy(func(ctx *zoox.Context, cfg *middleware.ProxyConfig) (next, stop bool, err error) {
		cfg.Config.TrustProxy = c.cfg.Proxy.TrustProxy

		reqStart := time.Now()

		// CONNECT is a proxy-protocol method. Match it by TLS SNI, not by the
		// destination authority in HTTP Host, and hand it to the dedicated tunnel path.
		if ctx.Method == http.MethodConnect {
			return c.handleConnectProxy(ctx)
		}

		// An HTTPS proxy can also receive plain-HTTP targets in absolute-form
		// (GET http://target/...). Route those by SNI to the same upstream proxy
		// instead of treating the target host as a normal ingress request.
		if ctx.Request.URL != nil && ctx.Request.URL.IsAbs() && ctx.Request.TLS != nil {
			if _, _, _, err := c.matchConnectProxy(strings.ToLower(ctx.Request.TLS.ServerName)); err == nil {
				return c.handleHTTPProxy(ctx)
			}
		}

		hostname := ctx.Hostname()
		method := ctx.Method
		path := ctx.Path
		rawQuery := ctx.Request.URL.RawQuery
		pageDetail := ErrorPageDetail{Hostname: hostname, Path: path, Method: method}
		c.fillProxyErrorPages(cfg, ctx.Request, pageDetail)

		if shouldRedirectFromHTTP(ctx.Request, path, c.cfg) {
			redirectURL := buildHTTPSRedirectURL(hostname, path, rawQuery, c.cfg.HTTPS.Port)
			rf := c.cfg.HTTPS.RedirectFromHTTP
			behavior, err := effectiveHTTPRedirectBehavior(rf)
			if err != nil {
				c.app.Logger().Warnf("redirect_from_http: %s", err)
				ctx.Status(http.StatusInternalServerError)
				return false, true, nil
			}
			applyRedirectBehavior(ctx, redirectURL, behavior)
			return false, true, nil
		}

		serviceIns, matchedRule, pathBackend, hostSm, pathSm, ruleIdx, pathIdx, err := c.match(ctx, hostname, path)
		if err != nil {
			c.app.Logger().Warnf("no route matched (host: %s, path: %s): %s", hostname, path, err)
			c.writeErrorPage(ctx, http.StatusNotFound, c.securityGlobal(), ErrorPageDetail{
				Hostname: hostname,
				Path:     path,
				Method:   method,
				Reason:   matchErrorReason(err),
			})
			return false, true, nil
		}

		secProf := c.securityForMatch(ruleIdx, pathIdx)
		secTarget := "-"
		if serviceIns != nil {
			secTarget = serviceIns.Target()
		}
		if c.handleSecurityPreflight(ctx, secProf, hostname, secTarget, method, path, ctx.Request.Proto, reqStart) {
			return false, true, nil
		}

		// Runtime ban list: an operational control that is deliberately
		// independent from waf.enabled (a ban must survive an emergency
		// "turn WAF off") and takes precedence over the allow allowlist.
		// Checked before rate limiting so a banned client gets 403 rather
		// than 429. Replacing the snapshot never triggers a config reload.
		if banSet := c.banSet.Load(); banSet != nil {
			if hit := banSet.Check(ctx.Request, hostname); hit != nil {
				if c.banHitCallback != nil {
					c.banHitCallback.OnBanHit(hit.ID)
				}
				if c.wafCallback != nil {
					ua := ""
					if ctx.Request != nil {
						ua = ctx.Request.UserAgent()
					}
					c.wafCallback.OnWAFEvent("ban", hit.Label, hostname, path, hit.ClientIP, ua)
				}
				c.writeErrorPage(ctx, http.StatusForbidden, secProf, pageDetail)
				target := "-"
				if serviceIns != nil {
					target = serviceIns.Target()
				}
				c.logAccess(ctx, hostname, target, method, path, ctx.Request.Proto, http.StatusForbidden, time.Since(reqStart), accessLogMeta{
					BanBlock:               true,
					UpstreamStatus:         http.StatusForbidden,
					UpstreamResponseLength: -1,
				})
				return false, true, nil
			}
		}

		if c.rateLimits != nil {
			var ruleRL *ratelimit.Policy
			if ruleIdx >= 0 && ruleIdx < len(c.rateLimits.ByRule) {
				ruleRL = c.rateLimits.ByRule[ruleIdx]
			}
			rlRes := ratelimit.Check(ctx.Request, c.rateLimits.Global, ruleRL, ruleIdx)
			if rlRes.Blocked {
				ratelimit.WriteResponseHeaders(ctx.SetHeader, ctx.Request, c.rateLimits.Global, ruleRL, ruleIdx, rlRes)
				applySecurityHeaders(ctx, secProf)
				ctx.Status(http.StatusTooManyRequests)
				ctx.String(http.StatusTooManyRequests, "Too Many Requests")
				target := "-"
				if serviceIns != nil {
					target = serviceIns.Target()
				}
				c.logAccess(ctx, hostname, target, method, path, ctx.Request.Proto, http.StatusTooManyRequests, time.Since(reqStart), accessLogMeta{
					RateLimitBlock:         true,
					UpstreamStatus:         http.StatusTooManyRequests,
					UpstreamResponseLength: -1,
				})
				return false, true, nil
			}
			ratelimit.WriteResponseHeaders(ctx.SetHeader, ctx.Request, c.rateLimits.Global, ruleRL, ruleIdx, rlRes)
		}

		wafProf := c.wafFallback
		if ruleIdx >= 0 && ruleIdx < len(c.wafByRuleIdx) {
			wafProf = c.wafByRuleIdx[ruleIdx]
		}
		ipAllowBypass := false
		if c.isWAFProfileActive(wafProf) {
			wafRes := waf.CheckRequestWithMeta(wafProf, ctx.Request, hostname, path, method, func(action, rule, clientIP string) {
				if c.wafCallback != nil {
					ua := ""
					if ctx.Request != nil {
						ua = ctx.Request.UserAgent()
					}
					c.wafCallback.OnWAFEvent(action, rule, hostname, path, clientIP, ua)
				}
			})
			ipAllowBypass = wafRes.IPAllowBypass
			if wafRes.Blocked {
				if shouldUseWAFErrorPage(wafProf.BlockStatus, wafProf.BlockContentType, wafProf.BlockBody) {
					c.writeErrorPage(ctx, http.StatusForbidden, secProf, pageDetail)
				} else {
					ctx.SetHeader("Content-Type", wafProf.BlockContentType)
					applySecurityHeaders(ctx, secProf)
					ctx.String(wafProf.BlockStatus, wafProf.BlockBody)
				}
				target := "-"
				if serviceIns != nil {
					target = serviceIns.Target()
				}
				c.logAccess(ctx, hostname, target, method, path, ctx.Request.Proto, wafProf.BlockStatus, time.Since(reqStart), accessLogMeta{
					WAFBlock:               true,
					IPAllowBypass:          ipAllowBypass,
					UpstreamStatus:         wafProf.BlockStatus,
					UpstreamResponseLength: -1,
				})
				return false, true, nil
			}
		}

		if block, settings, window := c.maintenanceDecision(ruleIdx, hostname, path, ctx.Request); block {
			c.writeMaintenanceResponse(ctx, secProf, settings, window, pageDetail)
			target := "-"
			if serviceIns != nil {
				target = serviceIns.Target()
			}
			c.logAccess(ctx, hostname, target, method, path, ctx.Request.Proto, http.StatusServiceUnavailable, time.Since(reqStart), accessLogMeta{
				MaintenanceBlock:       true,
				UpstreamStatus:         http.StatusServiceUnavailable,
				UpstreamResponseLength: -1,
			})
			return false, true, nil
		}

		// After route resolution: apply backend.redirect when Redirect.URL is set (path backend overrides rule backend).
		// Redirect-only configs keep Backend.Type as default "service" with backend.redirect only; otherwise matched upstream proxy continues below.
		// Next block handles Backend.Type "handler".
		var redirectURL string
		var redirectBehavior RedirectBehavior
		var hasRedirect bool
		// Host-level (and fallback) redirects keep the request path and query for whole-site moves.
		// paths[].backend.redirect defaults to the configured url as-is unless preserve_path is set.
		preserveRedirectPath := true

		if pathBackend != nil && pathBackend.Redirect.URL != "" {
			redirectURL = pathBackend.Redirect.URL
			preserveRedirectPath = pathBackend.Redirect.PreservePath
			behavior, err := effectiveRuleRedirectBehavior(pathBackend.Redirect)
			if err != nil {
				return false, true, err
			}
			redirectBehavior = behavior
			hasRedirect = true
		} else if matchedRule.Backend.Redirect.URL != "" && pathBackend == nil {
			redirectURL = matchedRule.Backend.Redirect.URL
			behavior, err := effectiveRuleRedirectBehavior(matchedRule.Backend.Redirect)
			if err != nil {
				return false, true, err
			}
			redirectBehavior = behavior
			hasRedirect = true
		}

		if hasRedirect {
			// Optional HTTP cache: same fingerprint as handler/service; store GET redirects after URL expansion (see http_cache.go).
			rb := effectiveRouteBackend(matchedRule, pathBackend)
			policyRedirect := httpCachePolicyForRequest(path, normalizeHTTPCache(rb.Cache))
			var redirectCacheKey string
			redirectCacheStart := time.Now()
			var mayStoreRedirect bool
			if policyRedirect != nil && httpCacheMethodAllowed(method, policyRedirect) && !httpCacheRequestBypasses(ctx.Request, policyRedirect) {
				if prepared, skip := httpCachePrepareRequest(ctx, policyRedirect); skip {
					policyRedirect = nil
				} else {
					policyRedirect = prepared
				}
			}
			if policyRedirect != nil && httpCacheMethodAllowed(method, policyRedirect) && !httpCacheRequestBypasses(ctx.Request, policyRedirect) {
				redirectCacheKey = buildHTTPCacheStorageKey(ctx.Request, hostname, path, policyRedirect)
				applySecurityHeaders(ctx, secProf)
				if hit, code, ulen := tryServeHTTPCache(ctx, policyRedirect, redirectCacheKey); hit {
					rdDur := time.Since(redirectCacheStart)
					c.logAccess(ctx, hostname, "redirect", method, path, ctx.Request.Proto, code, rdDur, accessLogMeta{
						IPAllowBypass:          ipAllowBypass,
						CacheHit:               true,
						UpstreamStatus:         code,
						UpstreamResponseLength: ulen,
						UpstreamResponseTime:   rdDur,
					})
					return false, true, nil
				}
				mayStoreRedirect = method == http.MethodGet
			}

			redirectURL = expandRedirectURL(matchedRule, hostname, redirectURL, hostSm, pathSm)
			scheme := schemeHTTP
			if ctx.Request.TLS != nil || strings.EqualFold(ctx.Request.Header.Get(headerXForwardedProto), schemeHTTPS) {
				scheme = schemeHTTPS
			}
			redirectURL = finalizeRedirectURL(redirectURL, scheme, path, ctx.Request.URL.RawQuery, preserveRedirectPath)

			if mayStoreRedirect && policyRedirect != nil && redirectCacheKey != "" {
				code := redirectStatusCode(redirectBehavior)
				if httpCacheShouldStoreRedirect(code, redirectURL) {
					h := http.Header{}
					h.Set("Location", redirectURL)
					ttl := httpCacheTTLFromResponseHeader(h, policyRedirect.TTL)
					ent := &httpCacheEntry{
						StatusCode: code,
						Header:     map[string][]string{"Location": {redirectURL}},
						Body:       nil,
					}
					_ = ctx.Cache().Set(redirectCacheKey, ent, ttl)
				}
			}

			applySecurityHeaders(ctx, secProf)
			applyRedirectBehavior(ctx, redirectURL, redirectBehavior)
			rdCode := redirectStatusCode(redirectBehavior)
			c.logAccess(ctx, hostname, "redirect", method, path, ctx.Request.Proto, rdCode, time.Since(redirectCacheStart), accessLogMeta{
				IPAllowBypass:          ipAllowBypass,
				UpstreamStatus:         rdCode,
				UpstreamResponseLength: -1,
			})

			return false, true, nil
		}

		// handler: check path-level backend first, then host-level backend
		var handlerCfg *rule.Handler
		if pathBackend != nil && getBackendType(*pathBackend) == backendTypeHandler {
			handlerCfg = &pathBackend.Handler
		} else if getBackendType(matchedRule.Backend) == backendTypeHandler {
			handlerCfg = &matchedRule.Backend.Handler
		}

		if handlerCfg != nil {
			// Optional HTTP cache for handler backends: try GET/HEAD read; on GET miss capture body via zooxHTTPCacheCaptureRW for later Set.
			origWriter := ctx.Writer
			handlerType := handlerCfg.Type
			if handlerType == "" {
				handlerType = handlerTypeStaticResponse
			}

			rb := effectiveRouteBackend(matchedRule, pathBackend)
			policyHandler := httpCachePolicyForRequest(path, normalizeHTTPCache(rb.Cache))
			var handlerCacheKey string
			var captureBuf *bytes.Buffer
			handlerCacheStart := time.Now()
			if policyHandler != nil && httpCacheMethodAllowed(method, policyHandler) && !httpCacheRequestBypasses(ctx.Request, policyHandler) {
				if prepared, skip := httpCachePrepareRequest(ctx, policyHandler); skip {
					policyHandler = nil
				} else {
					policyHandler = prepared
				}
			}
			if policyHandler != nil && httpCacheMethodAllowed(method, policyHandler) && !httpCacheRequestBypasses(ctx.Request, policyHandler) {
				handlerCacheKey = buildHTTPCacheStorageKey(ctx.Request, hostname, path, policyHandler)
				applySecurityHeaders(ctx, secProf)
				hitCoding := c.compressionCodingForHandlerCache(ctx, ruleIdx, pathIdx, handlerType)
				handlerCacheProfile := c.compressionProfileForMatch(ruleIdx, pathIdx)
				if hit, appliedCoding, code, ulen := serveHTTPCacheHitCompressed(ctx, policyHandler, handlerCacheKey, handlerCacheProfile, hitCoding); hit {
					hDur := time.Since(handlerCacheStart)
					meta := accessLogMeta{
						IPAllowBypass:          ipAllowBypass,
						CacheHit:               true,
						Compression:            compressionLogValueForPolicy(handlerCacheProfile, ctx.Request.Method, path, compressionLogValue(appliedCoding)),
						UpstreamStatus:         code,
						UpstreamResponseLength: ulen,
						UpstreamResponseTime:   hDur,
					}
					c.logAccess(ctx, hostname, handlerAccessTarget(handlerType), method, path, ctx.Request.Proto, code, hDur, meta)
					return false, true, nil
				}
				if httpCacheShouldCaptureHandlerResponse(method, policyHandler) {
					captureBuf = &bytes.Buffer{}
					ctx.Writer = &zooxHTTPCacheCaptureRW{ResponseWriter: origWriter, buf: captureBuf}
				}
			}
			defer func() {
				if captureBuf != nil {
					ctx.Writer = origWriter
				}
			}()

			handlerStart := time.Now()
			applySecurityHeaders(ctx, secProf)

			handlerCompression := compression.Identity
			handlerCompressionProfile := c.compressionProfileForMatch(ruleIdx, pathIdx)
			handlerCacheStored := false

			switch handlerType {
			case handlerTypeStaticResponse:
				for k, v := range handlerCfg.Headers {
					ctx.Writer.Header().Set(k, v)
				}

				statusCode := int(handlerCfg.StatusCode)
				if statusCode == 0 {
					statusCode = http.StatusOK
				}
				ctx.Status(statusCode)
				ctx.Writer.Write([]byte(handlerCfg.Body))
			case handlerTypeFileServer:
				if handlerCfg.RootDir == "" {
					return false, false, proxy.NewHTTPError(http.StatusInternalServerError, "handler.root_dir is required for file_server")
				}

				indexFile := handlerCfg.IndexFile
				if indexFile == "" {
					indexFile = "index.html"
				}

				filePath := strings.TrimPrefix(pathlib.Clean(ctx.Path), "/")
				if filePath == "" || strings.HasSuffix(ctx.Path, "/") {
					filePath = indexFile
				}
				targetFilePath := filepath.Join(handlerCfg.RootDir, filepath.FromSlash(filePath))

				content, err := os.ReadFile(targetFilePath)
				if err != nil {
					return false, false, proxy.NewHTTPError(http.StatusNotFound, "Not Found")
				}

				if contentType := mime.TypeByExtension(filepath.Ext(targetFilePath)); contentType != "" {
					ctx.Writer.Header().Set("Content-Type", contentType)
				}

				// Static asset compression: file_server reads the whole file into
				// memory, so the body can be compressed directly and Content-Length
				// kept exact. The backend cache keeps storing the identity body.
				fileExt := filepath.Ext(targetFilePath)
				profile := handlerCompressionProfile
				if coding := c.compressionCodingForFileServer(ctx, ruleIdx, pathIdx, fileExt); coding != compression.Identity && profile != nil &&
					profile.ResponseCompressible(http.StatusOK, ctx.Writer.Header()) && profile.SizeEligible(int64(len(content))) {
					if encoded, cerr := compression.CompressBuffer(coding, profile.Level(coding), content); cerr == nil {
						handlerCompression = coding
						var identityHeader map[string][]string
						if policyHandler != nil {
							identityHeader = cloneHeadersForCache(ctx.Writer.Header(), policyHandler.SkipVary)
						}
						applyCompressionHeaders(ctx.Writer.Header(), coding, int64(len(encoded)))
						ctx.Status(http.StatusOK)
						ctx.Writer.Write(encoded)
						// The generic end-of-handler cache store tears down the
						// captured bytes with whatever headers are live; after
						// compression that capture holds the encoded body. Never
						// let it be persisted as an identity entry: the identity
						// body is stored explicitly below (when eligible).
						handlerCacheStored = true
						if identityHeader != nil && handlerCacheKey != "" && httpCacheShouldStoreHandler(http.StatusOK, http.Header(identityHeader), len(content), policyHandler) {
							ttl := httpCacheTTLFromResponseHeader(http.Header(identityHeader), policyHandler.TTL)
							ent := &httpCacheEntry{
								StatusCode: http.StatusOK,
								Header:     identityHeader,
								Body:       append([]byte(nil), content...),
							}
							_ = ctx.Cache().Set(handlerCacheKey, ent, ttl)
							handlerCacheStored = true
						}
					}
				}
				if handlerCompression == compression.Identity {
					ctx.Status(http.StatusOK)
					ctx.Writer.Write(content)
				}
			case handlerTypeTemplates:
				if handlerCfg.RootDir == "" {
					return false, false, proxy.NewHTTPError(http.StatusInternalServerError, "handler.root_dir is required for templates")
				}

				templatePath := strings.TrimPrefix(pathlib.Clean(ctx.Path), "/")
				if templatePath == "" || strings.HasSuffix(ctx.Path, "/") {
					templatePath = "index.html"
				}
				targetTemplatePath := filepath.Join(handlerCfg.RootDir, filepath.FromSlash(templatePath))

				tpl, err := template.ParseFiles(targetTemplatePath)
				if err != nil {
					return false, false, proxy.NewHTTPError(http.StatusNotFound, "Not Found")
				}

				ctx.Status(http.StatusOK)
				if err := tpl.Execute(ctx.Writer, map[string]any{
					"Path":   ctx.Path,
					"Method": ctx.Method,
				}); err != nil {
					return false, false, proxy.NewHTTPError(http.StatusInternalServerError, "Template Render Failed")
				}
			case handlerTypeScript:
				if err := executeHandlerScript(ctx, handlerCfg); err != nil {
					return false, false, proxy.NewHTTPError(http.StatusInternalServerError, err.Error())
				}
			default:
				return false, false, proxy.NewHTTPError(http.StatusInternalServerError, fmt.Sprintf("unsupported handler.type: %s", handlerType))
			}

			if captureBuf != nil && !handlerCacheStored && policyHandler != nil && handlerCacheKey != "" {
				// Persist handler output only when policy and response headers allow (200, no Vary / no-store / Set-Cookie, size cap).
				st := ctx.Writer.Status()
				hdr := ctx.Writer.Header()
				ttl := httpCacheTTLFromResponseHeader(hdr, policyHandler.TTL)
				if httpCacheShouldStoreHandler(st, hdr, captureBuf.Len(), policyHandler) {
					ent := &httpCacheEntry{
						StatusCode: st,
						Header:     cloneHeadersForCache(hdr, policyHandler.SkipVary),
						Body:       append([]byte(nil), captureBuf.Bytes()...),
					}
					_ = ctx.Cache().Set(handlerCacheKey, ent, ttl)
				}
			}

			handlerStatusCode := ctx.Writer.Status()
			handlerDuration := time.Since(handlerStart)
			var respLen int64 = -1
			if captureBuf != nil {
				respLen = int64(captureBuf.Len())
			}
			c.logAccess(ctx, hostname, handlerAccessTarget(handlerType), method, path, ctx.Request.Proto, handlerStatusCode, handlerDuration, accessLogMeta{
				IPAllowBypass:          ipAllowBypass,
				Compression:            compressionLogValueForPolicy(handlerCompressionProfile, ctx.Request.Method, path, compressionLogValue(handlerCompression)),
				UpstreamStatus:         handlerStatusCode,
				UpstreamResponseLength: respLen,
				UpstreamResponseTime:   handlerDuration,
			})

			return false, true, nil
		}

		// If there's only redirect config but no service, skip validation
		if serviceIns.Name == "" {
			c.app.Logger().Errorf("service name is empty for host: %s, path: %s", hostname, path)
			return false, false, proxy.NewHTTPError(500, "Service configuration is invalid")
		}

		// Authentication: auth.exclude_paths exempts matching paths from both the
		// OAuth2/OIDC session flow and credential validation. Every other phase
		// (bans, rate limit, WAF, maintenance) already ran above and still applies.
		authEnabled := serviceIns.Auth.IsEnabled()
		authSkip := authEnabled && authExcludePathMatches(&serviceIns.Auth, path)

		// Handle OAuth2 / OIDC session authentication (redirect flow).
		if authEnabled && !authSkip {
			switch serviceIns.Auth.Type {
			case authTypeOAuth2:
				redirected, err := serviceIns.ValidateOAuth2(ctx)
				if err != nil {
					// The OAuth2 loop breaker either performs one automatic recovery
					// (302 after cleaning stale login state) or, when a retry already
					// happened recently, stops redirecting with a recovery page.
					var loopErr *service.OAuth2LoopBreakerError
					if errors.As(err, &loopErr) {
						ctx.SetHeader("Cache-Control", "no-store")
						if loopErr.Recover {
							ctx.SetHeader(service.OAuth2AuthRecoverHeader, "1")
							ctx.RedirectTemporary(loopErr.RecoveryURL)
							return false, true, nil
						}
						ctx.SetHeader(service.OAuth2AuthLoopHeader, "1")
						c.writeOAuth2LoopBreakerPage(ctx, secProf, pageDetail, loopErr)
						return false, true, nil
					}
					// API/XHR callers get 401 JSON instead of a 302 to the IdP:
					// fetch() silently follows redirects, so a single-page app
					// would otherwise keep its page, retry its API calls and mint
					// a fresh OAuth state on every attempt (authorization loop).
					var apiErr *service.OAuth2APIUnauthorizedError
					if errors.As(err, &apiErr) {
						c.writeOAuth2APIUnauthorized(ctx, secProf, pageDetail)
						return false, true, nil
					}
					c.app.Logger().Warnf("oauth2 authentication failed for host: %s: %s", hostname, err)
					setUnauthorizedChallenge(ctx, serviceIns)
					c.writeErrorPage(ctx, http.StatusUnauthorized, secProf, pageDetail)
					return false, true, nil
				}
				if redirected {
					return false, true, nil
				}
				if serviceIns.Auth.OAuth2.Connect.Enabled {
					if err := serviceIns.InjectConnectHeaders(ctx); err != nil {
						c.app.Logger().Warnf("failed to inject connect headers: %v", err)
					}
				}
			case authTypeOIDC:
				if strings.TrimSpace(serviceIns.Auth.OIDC.Provider) != "" {
					redirected, err := serviceIns.ValidateOIDCSession(ctx)
					if err != nil {
						var loopErr *service.OAuth2LoopBreakerError
						if errors.As(err, &loopErr) {
							ctx.SetHeader("Cache-Control", "no-store")
							if loopErr.Recover {
								ctx.SetHeader(service.OAuth2AuthRecoverHeader, "1")
								ctx.RedirectTemporary(loopErr.RecoveryURL)
								return false, true, nil
							}
							ctx.SetHeader(service.OAuth2AuthLoopHeader, "1")
							c.writeOAuth2LoopBreakerPage(ctx, secProf, pageDetail, loopErr)
							return false, true, nil
						}
						var apiErr *service.OAuth2APIUnauthorizedError
						if errors.As(err, &apiErr) {
							c.writeOAuth2APIUnauthorized(ctx, secProf, pageDetail)
							return false, true, nil
						}
						c.app.Logger().Warnf("oidc authentication failed for host: %s: %s", hostname, err)
						setUnauthorizedChallenge(ctx, serviceIns)
						c.writeErrorPage(ctx, http.StatusUnauthorized, secProf, pageDetail)
						return false, true, nil
					}
					if redirected {
						return false, true, nil
					}
				}
			}
		}

		// Validate client authentication before processing request
		if !authSkip {
			if err := serviceIns.ValidateAuth(ctx.Request); err != nil {
				c.app.Logger().Warnf("authentication failed for host: %s, path: %s: %s", hostname, path, err)
				setUnauthorizedChallenge(ctx, serviceIns)
				c.writeErrorPage(ctx, http.StatusUnauthorized, secProf, pageDetail)
				return false, true, nil
			}
		}

		if err := serviceIns.Validate(); err != nil {
			return false, false, proxy.NewHTTPError(500, err.Error())
		}

		ips, err := serviceIns.CheckDNS()
		if err != nil {
			c.app.Logger().Errorf("check dns error (service=%s host=%s path=%s): %s", serviceIns.Name, hostname, path, err)

			// Classify by the lookup error itself, not by the matched rule's
			// host type. A name that does not exist (the upstream service was
			// removed / never deployed) is a routing miss and must answer 404;
			// a name that exists but cannot be resolved right now (resolver
			// outage, timeout, SERVFAIL) is a service availability problem and
			// answers 503. Exact hosts and the fallback rule hit removed
			// services just as often as wildcard/regex rules do, so the old
			// host-type split inverted the two cases.
			if service.IsNotFound(err) {
				c.writeErrorPage(ctx, http.StatusNotFound, secProf, ErrorPageDetail{
					Hostname: hostname,
					Path:     path,
					Method:   method,
					Reason:   fmt.Sprintf("Service: %s · %s", serviceIns.Name, err.Error()),
				})
				return false, true, nil
			}

			c.writeErrorPage(ctx, http.StatusServiceUnavailable, secProf, ErrorPageDetail{
				Hostname: hostname,
				Path:     path,
				Method:   method,
				Reason:   err.Error(),
			})
			return false, true, nil
		}

		ctx.Logger.Debugf("[dns] service(%s) is ok (ips: %s)", serviceIns.Name, strings.Join(ips, ", "))

		// apply delay if configured
		if serviceIns.Request.Delay > 0 {
			delayDuration := time.Duration(serviceIns.Request.Delay) * time.Millisecond
			ctx.Logger.Debugf("[delay] applying delay of %v for service %s", delayDuration, serviceIns.Name)
			time.Sleep(delayDuration)
		}

		// apply timeout to the request context if configured
		if serviceIns.Request.Timeout > 0 {
			timeoutDuration := time.Duration(serviceIns.Request.Timeout) * time.Second
			ctx.Logger.Debugf("[timeout] setting timeout of %v for service %s", timeoutDuration, serviceIns.Name)
			timeoutCtx, cancel := context.WithTimeout(ctx.Request.Context(), timeoutDuration)
			_ = cancel // cancel will be called when request completes or context expires
			ctx.Request = ctx.Request.WithContext(timeoutCtx)
		}

		proxyStart := time.Now()

		// Static asset compression policy for this route/path. The negotiated
		// coding is also used to decide whether the upstream Accept-Encoding is
		// pinned to identity (compression.upstream_accept_encoding: prefer_identity).
		serviceCompressionProfile := c.compressionProfileForMatch(ruleIdx, pathIdx)
		serviceCompressionCoding := c.compressionCodingForProxy(ctx, ruleIdx, pathIdx)
		serviceCompressionPreferIdentity := serviceCompressionCoding != compression.Identity &&
			serviceCompressionProfile != nil &&
			serviceCompressionProfile.UpstreamAcceptEncodingMode() != compression.UpstreamPassthrough

		// Service HTTP cache: read before RoundTrip; write in OnResponse after buffering (GET upstream responses only for populate).
		routeBackend := effectiveRouteBackend(matchedRule, pathBackend)
		pc := httpCachePolicyForRequest(path, normalizeHTTPCache(routeBackend.Cache))
		var httpCacheStoreKey string
		var httpCacheMayStore bool
		if pc != nil {
			if httpCacheMethodAllowed(method, pc) && !httpCacheRequestBypasses(ctx.Request, pc) {
				if prepared, skip := httpCachePrepareRequest(ctx, pc); skip {
					pc = nil
				} else {
					pc = prepared
				}
			}
			if pc != nil && httpCacheMethodAllowed(method, pc) && !httpCacheRequestBypasses(ctx.Request, pc) {
				httpCacheStoreKey = buildHTTPCacheStorageKey(ctx.Request, hostname, path, pc)
				applySecurityHeaders(ctx, secProf)
				if hit, appliedCoding, code, ulen := serveHTTPCacheHitCompressed(ctx, pc, httpCacheStoreKey, serviceCompressionProfile, serviceCompressionCoding); hit {
					hitDur := time.Since(proxyStart)
					meta := accessLogMeta{
						IPAllowBypass:          ipAllowBypass,
						AuthSkip:               authSkip,
						CacheHit:               true,
						UpstreamStatus:         code,
						UpstreamResponseLength: ulen,
						UpstreamResponseTime:   hitDur,
					}
					meta.Compression = compressionLogValueForPolicy(serviceCompressionProfile, ctx.Request.Method, path, compressionLogValue(appliedCoding))
					c.logAccess(ctx, hostname, serviceIns.Target(), method, path, ctx.Request.Proto, code, hitDur, meta)
					return false, true, nil
				}
				httpCacheMayStore = true
			}
		}

		hostRewrite := effectiveHostRewrite(serviceIns, pathBackend, matchedRule)

		// request.headers_remove: remembered on the request context and applied by
		// the outbound Transport, i.e. after go-zoox/proxy synthesises X-Real-IP and
		// X-Forwarded-* (see core/proxy_strip_headers.go).
		if len(serviceIns.Request.RemoveHeadersCompiled) > 0 {
			ctx.Request = withProxyStripHeaders(ctx.Request, serviceIns.Request.RemoveHeadersCompiled)
		}

		cfg.OnRequest = func(req, inReq *http.Request) error {
			req.URL.Scheme = serviceIns.Protocol
			req.URL.Host = serviceIns.Host()

			// apply host
			if hostRewrite {
				req.Host = serviceIns.Host()
			}

			// apply path
			req.URL.Path = serviceIns.Rewrite(req.URL.Path)

			// apply headers
			for k, v := range serviceIns.Request.Headers {
				req.Header.Set(k, v)
			}

			// compression: when prefer_identity is configured, keep the upstream
			// response uncompressed so ingress can negotiate the client's best
			// coding itself (equivalent to nginx's proxy_set_header Accept-Encoding "").
			if serviceCompressionPreferIdentity {
				req.Header.Set("Accept-Encoding", "identity")
			}

			// apply query
			if serviceIns.Request.Query != nil {
				originQuery := req.URL.Query()
				for k, v := range serviceIns.Request.Query {
					originQuery.Set(k, v)
				}
				req.URL.RawQuery = originQuery.Encode()
			}

			// apply timeout to the request context if configured
			if serviceIns.Request.Timeout > 0 {
				timeoutDuration := time.Duration(serviceIns.Request.Timeout) * time.Second
				timeoutCtx, cancel := context.WithTimeout(req.Context(), timeoutDuration)
				_ = cancel // cancel will be called when request completes or context expires
				req = req.WithContext(timeoutCtx)
			}

			// plugins
			for _, plugin := range c.plugins {
				if err := plugin.OnRequest(ctx, req); err != nil {
					return err
				}
			}

			return nil
		}

		cfg.OnResponse = func(res *http.Response, inReq *http.Request) error {
			for k, v := range serviceIns.Response.Headers {
				res.Header.Set(k, v)
			}

			if secProf != nil && secProf.Active {
				security.ApplyHeaders(res.Header, secProf, inReq)
			}

			// plugins
			for _, plugin := range c.plugins {
				if err := plugin.OnResponse(ctx, res); err != nil {
					return err
				}
			}

			res.Header.Set("X-Powered-By", fmt.Sprintf("gozoox-ingress/%s", c.version))

			// Service HTTP cache write: headers are final after plugins; allowed methods may extend the shared ctx.Cache.
			if pc != nil && httpCacheMayStore && httpCacheStoreKey != "" && httpCacheMethodAllowed(inReq.Method, pc) {
				body, err := io.ReadAll(res.Body)
				_ = res.Body.Close()
				if err != nil {
					return err
				}
				if httpCacheShouldStore(res, len(body), pc) {
					ttl := httpCacheResponseTTL(res, pc.TTL)
					ent := &httpCacheEntry{
						StatusCode: res.StatusCode,
						Header:     cloneHeadersForCache(res.Header, pc.SkipVary),
						Body:       append([]byte(nil), body...),
					}
					_ = ctx.Cache().Set(httpCacheStoreKey, ent, ttl)
				}
				res.Body = io.NopCloser(bytes.NewReader(body))
			}

			// Static asset compression happens after the backend cache stored the
			// identity body (so hits can be compressed per client) and before the
			// access log line is emitted, which records the applied coding.
			//
			// upstreamResponseLength keeps the origin length for the access log;
			// compressProxyResponse rewrites res.ContentLength to the encoded size.
			upstreamResponseLength := res.ContentLength
			appliedCompression := ""
			if serviceCompressionProfile != nil && serviceCompressionProfile.Enabled() &&
				ctx.Request.Method == http.MethodGet && serviceCompressionProfile.StaticRequest(path) &&
				ctx.Request.Header.Get("Range") == "" {
				if compression.UpstreamEncoded(res.Header) {
					// Never double-compress: upstream compressed bodies are passed
					// through untouched in v1 (even when the client does not accept
					// that coding).
					appliedCompression = "upstream"
				} else if coding := serviceCompressionProfile.Negotiate(ctx.Request.Header.Get("Accept-Encoding")); coding != compression.Identity &&
					serviceCompressionProfile.ResponseCompressible(res.StatusCode, res.Header) {
					if err := compressProxyResponse(res, serviceCompressionProfile, coding); err != nil {
						return err
					}
					appliedCompression = string(coding)
				}
			}

			upstreamDuration := time.Since(proxyStart)
			c.logAccess(ctx, hostname, serviceIns.Target(), method, path, ctx.Request.Proto, res.StatusCode, upstreamDuration, accessLogMeta{
				IPAllowBypass:          ipAllowBypass,
				AuthSkip:               authSkip,
				Compression:            compressionLogValueForPolicy(serviceCompressionProfile, ctx.Request.Method, path, appliedCompression),
				UpstreamStatus:         res.StatusCode,
				UpstreamResponseLength: upstreamResponseLength,
				UpstreamResponseTime:   upstreamDuration,
				UpstreamAttempt:        proxyAttemptFromContext(ctx),
			})

			return nil
		}

		// Runtime proxy failures (dial/DNS errors, connection refused, dial or
		// response timeouts, TLS handshake failures, plugin errors) never travel
		// back through the middleware chain: go-zoox/proxy reports them through
		// OnError, whose default writes a bare text body ("Service Unavailable"
		// on connection refused, a plain 502 for everything else). Render the
		// configured ingress error page instead, so a down upstream looks like
		// the 404/503 pages produced everywhere else in ingress.
		cfg.OnError = func(err error, _ http.ResponseWriter, _ *http.Request) {
			if err == nil {
				return
			}

			// The client is already gone (SSE/streaming disconnect, canceled
			// navigation): nobody can consume an error page and the upstream did
			// nothing wrong, so do not log it as an upstream failure.
			if proxyErrorIgnorable(err) {
				return
			}

			status := proxyRuntimeErrorStatus(err)
			kind := proxyErrorKind(err)
			attempt := proxyAttemptFromContext(ctx)
			ctx.Logger.Errorf("[proxy] upstream error (host=%s path=%s target=%s status=%d attempt=%d kind=%s): %s", hostname, path, serviceIns.Target(), status, attempt, kind, err)

			// The response has already started (e.g. a hijacked websocket), so
			// no error page can be rendered anymore.
			if ctx.Writer.Written() {
				return
			}

			// Protocol upgrade failures before the hijack (dial errors, upstream
			// refusing the switch) are normal HTTP responses: render the error
			// page too. Once hijacked, Written() is true and nothing is written
			// (zoox's ResponseWriter.Hijack marks the response as started).
			c.writeErrorPage(ctx, status, secProf, ErrorPageDetail{
				Hostname: hostname,
				Path:     path,
				Method:   method,
				Reason:   err.Error(),
			})

			// Upstream failures used to be invisible in the access log (and thus
			// in the metrics rollup); record them like any other request.
			c.logUpstreamFailure(ctx, hostname, serviceIns.Target(), method, path, status, kind, attempt, ipAllowBypass, authSkip, proxyStart)
		}

		return
	}))

	return nil
}

func shouldRedirectFromHTTP(req *http.Request, path string, cfg *Config) bool {
	// Only enable forced redirect when HTTPS listener is configured.
	if cfg.HTTPS.Port == 0 {
		return false
	}

	if !cfg.HTTPS.RedirectFromHTTP.Enabled {
		return false
	}

	if req.TLS != nil {
		return false
	}

	if strings.EqualFold(req.Header.Get(headerXForwardedProto), schemeHTTPS) {
		return false
	}

	for _, excludedPath := range cfg.HTTPS.RedirectFromHTTP.ExcludePaths {
		if path == excludedPath {
			return false
		}
	}

	return true
}

func buildHTTPSRedirectURL(hostname, path, rawQuery string, httpsPort int64) string {
	host := hostname
	if httpsPort != 0 && httpsPort != 443 {
		host = fmt.Sprintf("%s:%d", host, httpsPort)
	}

	redirectURL := fmt.Sprintf("https://%s%s", host, path)
	if rawQuery != "" {
		redirectURL = fmt.Sprintf("%s?%s", redirectURL, rawQuery)
	}

	return redirectURL
}

func setUnauthorizedChallenge(ctx *zoox.Context, serviceIns *service.Service) {
	if serviceIns == nil {
		return
	}
	switch serviceIns.Auth.Type {
	case authTypeBasic:
		ctx.Writer.Header().Set(headerWWWAuthenticate, authChallengeBasic)
	case authTypeBearer, authTypeJWT, authTypeOIDC:
		ctx.Writer.Header().Set(headerWWWAuthenticate, authChallengeBearer)
	}
}
