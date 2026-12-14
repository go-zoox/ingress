package service

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-zoox/ingress/core/oauth2url"
	"github.com/go-zoox/jwt"
	"github.com/go-zoox/logger"
	gozooxoauth2 "github.com/go-zoox/oauth2"
	"github.com/go-zoox/oauth2/create"
	"github.com/go-zoox/zoox"
)

// ---------------------------------------------------------------------------
// provider default URL mapping — used when the user only specifies a provider
// name and the corresponding go-zoox/oauth2 provider package handles the rest.
// ---------------------------------------------------------------------------

var supportedOAuth2Providers = map[string]bool{
	"doreamon":  true,
	"github":    true,
	"feishu":    true,
	"gitlab":    true,
	"slack":     true,
	"kakao":     true,
	"google":    true,
	"microsoft": true,
	"auth0":     true,
	"okta":      true,
}

// defaultOAuth2Scopes provides sensible default scopes for each provider when
// the user does not explicitly configure scopes in the YAML config.
var defaultOAuth2Scopes = map[string][]string{
	"github":    {"user:email"},
	"gitlab":    {"read_user"},
	"google":    {"openid", "profile", "email"},
	"microsoft": {"openid", "profile", "email"},
	"feishu":    {"user:email"},
	"slack":     {"users:read"},
	"auth0":     {"openid", "profile", "email"},
	"okta":      {"openid", "profile", "email"},
}

// ---------------------------------------------------------------------------
// ValidateOAuth2 handles the OAuth2 authentication flow within a zoox.Context.
//
// It returns (redirected, error). When redirected is true, the caller MUST
// stop further processing (the response has already been written).
// When redirected is false and error is nil, the user is authenticated;
// the caller should continue with the normal proxy flow.
// ---------------------------------------------------------------------------

// oauth2CallbackPath is the default path used for the OAuth2 redirect callback.
// When auth.oauth2.redirect_url is set, its path is used instead (see
// oauth2CallbackPathFor) so a provider-registered callback URL such as
// /login/doreamon/callback keeps working.
const oauth2CallbackPath = "/oauth2/callback"

// session key constants used with zoox ctx.Session().
const (
	sessOAuth2State    = "ingress_oauth2_state"
	sessOAuth2Token    = "ingress_oauth2_token"
	sessOAuth2User     = "ingress_oauth2_user"
	sessOAuth2Redirect = "ingress_oauth2_redirect"
	// sessOAuth2Flows holds a JSON map {state: originalURL} of in-flight logins so
	// concurrent flows on one session don't clobber a single state/redirect slot.
	sessOAuth2Flows = "ingress_oauth2_flows"
)

// Session cookie budget.
//
// The OAuth2 session (CSRF state, post-login URL, user, token) lives in an
// encrypted *client-side* cookie (zoox session, default cookie "gsession").
// Browsers silently drop cookies whose name+value exceeds ~4096 bytes; from
// then on every response that tries to persist the session is ignored, so a
// new CSRF state can never be stored and the callback fails with 401 until the
// cookie is invalidated (e.g. restarting ingress rotates the per-process
// session key). Keep the OAuth2 payload small and bounded so that cannot
// happen: the flow map used to grow to 64 entries and blow the limit.
const (
	// maxOAuth2Flows caps how many in-flight logins are tracked per browser.
	maxOAuth2Flows = 8
	// maxOAuth2FlowRedirectURLBytes caps the stored post-login URL
	// (query/fragment are dropped first when a URL is too long).
	maxOAuth2FlowRedirectURLBytes = 200
	// maxOAuth2FlowsBytes caps the JSON payload of the in-flight flow map.
	maxOAuth2FlowsBytes = 1536
	// maxOAuth2UserJSONBytes caps the JSON payload of the authenticated user.
	maxOAuth2UserJSONBytes = 768
)

// ValidateOAuth2 runs the OAuth2 authentication flow.
func (s *Service) ValidateOAuth2(ctx *zoox.Context) (redirected bool, err error) {
	cfg := s.Auth.OAuth2

	// 1. Is this the callback from the identity provider?
	if isOAuth2CallbackPath(ctx.Path, &cfg) {
		return s.handleOAuth2Callback(ctx, &cfg)
	}

	// 2. Does the user already have a valid session?
	if ctx.Session().Get(sessOAuth2User) != "" {
		// Session exists — user is authenticated. A bounce counter left over from
		// an abandoned login must not follow the user around.
		clearOAuth2LoopBreaker(ctx)
		return false, nil
	}

	// 3. No session — start (or restart) the authorize redirect. The loop breaker
	// runs inside beginOAuth2Login before any provider work.
	return s.beginOAuth2Login(ctx, &cfg, ctx.Request.URL.String())
}

// OAuth2APIUnauthorizedError tells the proxy to answer 401 JSON instead of
// starting an authorization-code redirect. See isOAuth2APIRequest.
type OAuth2APIUnauthorizedError struct{}

func (e *OAuth2APIUnauthorizedError) Error() string {
	return "oauth2: authentication required for api request"
}

// isOAuth2APIRequest reports whether an unauthenticated request must be
// answered with 401 JSON rather than a 302 to the identity provider.
//
// A fetch()/XHR silently follows the 302, ends up on the HTML login page (or
// fails with a cross-origin error), and the single-page app keeps running and
// retrying its API calls. Every retry minted a new OAuth state and another
// /authorize request — the "authorization loop" incident. Browser navigations
// (top-level page loads and iframe/frame/embed/object navigations) keep the
// redirect flow. Requests carrying no Accept and no Fetch Metadata hint keep
// the legacy redirect behavior so non-browser clients and httptest requests
// are unaffected.
func isOAuth2APIRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	if dest := strings.TrimSpace(req.Header.Get("Sec-Fetch-Dest")); dest != "" {
		switch strings.ToLower(dest) {
		case "document", "iframe", "frame", "embed", "object":
			return false
		}
		return true
	}
	if mode := strings.TrimSpace(req.Header.Get("Sec-Fetch-Mode")); mode != "" {
		return !strings.EqualFold(mode, "navigate")
	}
	if strings.EqualFold(strings.TrimSpace(req.Header.Get("X-Requested-With")), "XMLHttpRequest") {
		return true
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return true
	}
	accept := strings.ToLower(strings.TrimSpace(req.Header.Get("Accept")))
	if accept == "" {
		return false
	}
	// Browsers that predate Fetch Metadata still send an HTML Accept on
	// navigations. Anything else (application/json, */*, text/event-stream,
	// ...) is an API client.
	if strings.Contains(accept, "text/html") && !strings.Contains(accept, "application/json") {
		return false
	}
	return true
}

// beginOAuth2Login sends an unauthenticated browser to the identity provider.
// Every redirect to the provider goes through here — the initial challenge as well
// as the restart after an interrupted or stale callback — so the loop breaker sees
// all of them and a broken login can never bounce forever.
func (s *Service) beginOAuth2Login(ctx *zoox.Context, cfg *OAuth2Auth, originalURL string) (redirected bool, err error) {
	// API/XHR callers cannot follow a login redirect: answer 401 JSON instead of
	// redirecting. Run this before the loop breaker so API traffic neither
	// consumes nor trips the navigation budget.
	if isOAuth2APIRequest(ctx.Request) {
		return false, &OAuth2APIUnauthorizedError{}
	}

	// Bound repeated redirects before building another one.
	if err := s.checkOAuth2LoopBreaker(ctx, cfg); err != nil {
		return false, err
	}

	client, err := s.newOAuth2Client(ctx, cfg)
	if err != nil {
		return false, fmt.Errorf("failed to create oauth2 client: %w", err)
	}

	state, err := generateRandomState()
	if err != nil {
		return false, fmt.Errorf("failed to generate oauth2 state: %w", err)
	}

	// Save the original request URL so we can redirect back after login.
	// Stored per-login (keyed by state) so concurrent flows don't clobber each other.
	saveOAuth2FlowFor(ctx, cfg, state, originalURL)

	recordOAuth2AuthorizeRedirect()
	client.Authorize(state, func(loginURL string) {
		ctx.RedirectTemporary(loginURL)
	})
	return true, nil
}

// handleOAuth2Callback exchanges the authorization code for a token,
// fetches user info, stores it in the session, and redirects back to
// the original protected URL.
// All business logic lives inside the Callback closure, following the
// go-zoox/oauth2 library's intended pattern (as used in go-zoox/connect).
func (s *Service) handleOAuth2Callback(ctx *zoox.Context, cfg *OAuth2Auth) (redirected bool, err error) {
	code := ctx.Query().Get("code").String()
	state := ctx.Query().Get("state").String()

	if code == "" || state == "" {
		// A browser landed on the callback without a usable authorization response:
		// a refresh/back/bookmark of the callback URL, an interrupted navigation, or
		// a provider redirecting back without params (e.g. ?error=…). Answering 401
		// here dead-ended users on an error page; restarting the login is what the
		// browser flow expects, and the loop breaker keeps the restart bounded.
		if providerErr := ctx.Query().Get("error").String(); providerErr != "" {
			logger.Warnf("auth.oauth2.callback_incomplete host=%s reason=provider_error error=%q description=%q",
				ctx.Host(), providerErr, ctx.Query().Get("error_description").String())
		} else {
			logger.Warnf("auth.oauth2.callback_incomplete host=%s reason=missing_code_or_state path=%s", ctx.Host(), ctx.Path)
		}
		recordOAuth2CallbackIncomplete()
		return s.restartOAuth2Login(ctx, cfg, "callback_incomplete")
	}

	// Verify state matches to prevent CSRF. Flows are keyed by state so concurrent
	// logins each keep their own original-URL redirect (no single-slot clobber).
	//
	// The flow is only *read* here; it is consumed after a successful exchange so
	// a transient provider/network failure can be retried by reloading the
	// callback URL instead of permanently turning into "state mismatch".
	flowRedirect, ok := lookupOAuth2Flow(ctx, state)
	if !ok {
		return s.recoverOAuth2StaleState(ctx, cfg)
	}

	// Create the OAuth2 client and exchange the code.
	client, clientErr := s.newOAuth2Client(ctx, cfg)
	if clientErr != nil {
		recordOAuth2ExchangeFailure()
		return false, fmt.Errorf("oauth2 callback: %w", clientErr)
	}

	// go-zoox/oauth2 dereferences a nil error when the provider answers
	// `/token` with HTTP 200 and a JSON body carrying a non-zero `code`; turn such
	// a panic into a regular authentication failure (401) instead of a 500.
	defer func() {
		if r := recover(); r != nil {
			redirected = false
			err = fmt.Errorf("oauth2 callback exchange panic: %v", r)
		}
	}()

	// Following go-zoox/connect pattern: all handling (including redirect)
	// happens inside the Callback closure.
	client.Callback(code, state, func(user *gozooxoauth2.User, _ *gozooxoauth2.Token, cbErr error) {
		if cbErr != nil {
			recordOAuth2ExchangeFailure()
			err = fmt.Errorf("oauth2 callback exchange failed: %w", cbErr)
			return
		}

		// Redirect back to the original URL for THIS login flow.
		redirectURL := completeOAuth2Login(ctx, state, flowRedirect, user)
		enforceOAuth2SessionCookieBudget(ctx, cfg)
		ctx.RedirectTemporary(redirectURL)
		redirected = true
	})
	return
}

// completeOAuth2Login finishes a successful login: it consumes the in-flight
// flow, persists the (trimmed) user profile and returns the post-login redirect.
//
// The access/refresh token is intentionally NOT stored: nothing reads it, and
// every byte packed into the client-side session cookie brings the ~4KB browser
// cookie limit closer (the historic cause of callbacks failing with 401).
func completeOAuth2Login(ctx *zoox.Context, state, flowRedirect string, user *gozooxoauth2.User) (redirectURL string) {
	// Serialize first: nothing below may fail after the flow is consumed.
	userJSON := marshalOAuth2SessionUser(user)

	takeOAuth2Flow(ctx, state)

	ctx.Session().Set(sessOAuth2User, userJSON)
	if ctx.Session().Get(sessOAuth2Token) != "" {
		ctx.Session().Del(sessOAuth2Token)
	}
	clearOAuth2LoopBreaker(ctx)

	recordOAuth2CallbackOK()

	if flowRedirect == "" {
		return "/"
	}
	return flowRedirect
}

// recoverOAuth2StaleState handles a callback whose CSRF state is not present in
// the browser's cookies. That happens when:
//   - the provider sends a stale/replayed callback URL,
//   - the cookie was issued by another process/replica (session key rotated or
//     replicas without a shared secret_key),
//   - the browser silently dropped the cookie update because the session cookie
//     had grown past the ~4KB cookie limit (the historic "restart ingress to
//     recover" case).
//
// The unusable session cookie is deleted (a single tiny Set-Cookie the browser
// accepts even when it had been rejecting the previous oversized value) and the
// login is restarted, bounded by the loop breaker. v1.26.1 answered 401 here on
// the second failure and told the user to clear cookies; an interrupted login is
// not an unrecoverable error, so restart instead.
func (s *Service) recoverOAuth2StaleState(ctx *zoox.Context, cfg *OAuth2Auth) (redirected bool, err error) {
	// Already authenticated: a stale or replayed callback is harmless.
	if ctx.Session().Get(sessOAuth2User) != "" {
		ctx.RedirectTemporary("/")
		return true, nil
	}

	// Drop the whole (gateway) session cookie before retrying. Deleting the cookie
	// is the only way to guarantee a single small Set-Cookie header: the session
	// package flushes the entire payload on every mutation, so rewriting a trimmed
	// payload would first emit the legacy 4KB+ blob again (which the browser — and
	// some reverse proxies — reject). Safe here: a gateway session holds OAuth2
	// login state only and the user is not authenticated on this branch.
	deleteOAuth2SessionCookie(ctx)
	// The flow state lived in its own cookie after the upgrade; it is just as
	// unusable as the session when the state does not resolve.
	clearOAuth2FlowCookie(ctx)
	recordOAuth2CallbackStateMiss()
	logger.Warnf("auth.oauth2.metric name=oauth2_callback_state_miss_total value=1 host=%s", ctx.Host())

	return s.restartOAuth2Login(ctx, cfg, "stale_state")
}

// restartOAuth2Login starts a fresh authorize redirect after a callback that could
// not be completed (missing code/state, provider error, stale CSRF state). Any
// half-finished flow state is discarded and the new redirect still passes the loop
// breaker, so a provider that keeps bouncing the browser back cannot redirect
// forever.
func (s *Service) restartOAuth2Login(ctx *zoox.Context, cfg *OAuth2Auth, reason string) (redirected bool, err error) {
	// Already authenticated: never log a working session out because of a
	// replayed/interrupted callback.
	if ctx.Session().Get(sessOAuth2User) != "" {
		ctx.RedirectTemporary("/")
		return true, nil
	}

	clearOAuth2FlowCookie(ctx)
	for _, key := range []string{sessOAuth2Flows, sessOAuth2State, sessOAuth2Redirect} {
		if ctx.Session().Get(key) != "" {
			ctx.Session().Del(key)
		}
	}

	// The automatic recovery already ran for this browser and the retry failed at
	// the callback: stop here with the recovery page instead of starting yet another
	// round. A successful login clears the marker, so later failures start fresh.
	if hasOAuth2LoopTripCookie(ctx) {
		_, maxRedirects, window := oauth2LoopBreakerSettings(cfg)
		recordOAuth2LoopBreaker()
		logger.Warnf("auth.oauth2.metric name=oauth2_loop_breaker_total value=1 host=%s path=%s reason=%s count=%d window_seconds=%d",
			ctx.Host(), ctx.Path, reason, maxRedirects+1, int(window.Seconds()))
		return false, &OAuth2LoopBreakerError{Count: maxRedirects + 1, Window: window}
	}

	recordOAuth2LoginRestart()
	logger.Warnf("auth.oauth2.login_restart host=%s reason=%s path=%s", ctx.Host(), reason, ctx.Path)

	return s.beginOAuth2Login(ctx, cfg, "/")
}

// ---------------------------------------------------------------------------
// OAuth2 flow tracking
//
// The CSRF state and the post-login redirect URL are stored per flow (keyed by
// state) so concurrent logins on the same browser/session do not clobber a
// single shared slot — a common cause of intermittent 401 on the callback.
// A legacy single-state fallback keeps in-flight flows created by older versions
// working across a rolling upgrade.
// ---------------------------------------------------------------------------

func saveOAuth2Flow(ctx *zoox.Context, state, redirectURL string) {
	flows := readOAuth2Flows(ctx)
	flows = append(flows, oauth2Flow{State: state, Redirect: clampOAuth2RedirectURL(redirectURL)})
	writeOAuth2Flows(ctx, pruneOAuth2Flows(flows))

	// Legacy single-slot pointers are no longer written (they duplicated the
	// state/redirect in the cookie); drop them so existing oversized session
	// cookies shrink on the next login.
	if ctx.Session().Get(sessOAuth2State) != "" {
		ctx.Session().Del(sessOAuth2State)
	}
	if ctx.Session().Get(sessOAuth2Redirect) != "" {
		ctx.Session().Del(sessOAuth2Redirect)
	}
}

// saveOAuth2FlowFor records an in-flight login honoring auth.oauth2.cookies.
// flow_cookie: when enabled (default) the flow table is written to its own small
// cookie and removed from the session, so the session cookie cannot grow with
// the number of in-flight logins.
func saveOAuth2FlowFor(ctx *zoox.Context, cfg *OAuth2Auth, state, redirectURL string) {
	if !oauth2FlowCookieEnabled(cfg) {
		saveOAuth2Flow(ctx, state, redirectURL)
		enforceOAuth2SessionCookieBudget(ctx, cfg)
		return
	}

	flows, _ := readOAuth2FlowsFromCookieOrSession(ctx, cfg)
	flows = append(flows, oauth2Flow{State: state, Redirect: clampOAuth2FlowRedirect(redirectURL)})
	flows = pruneOAuth2FlowCookie(flows)
	writeOAuth2FlowCookie(ctx, flows)
	// The flow cookie holds the entries now; the session copy (and any other
	// OAuth2 state) must still fit the session budget.
	enforceOAuth2SessionCookieBudget(ctx, cfg)

	// The session copy is legacy now; drop it so pre-upgrade oversized sessions
	// shrink on the next login (in-flight flows are still readable from the
	// flow cookie set above).
	if ctx.Session().Get(sessOAuth2Flows) != "" {
		ctx.Session().Del(sessOAuth2Flows)
	}
	if ctx.Session().Get(sessOAuth2State) != "" {
		ctx.Session().Del(sessOAuth2State)
	}
	if ctx.Session().Get(sessOAuth2Redirect) != "" {
		ctx.Session().Del(sessOAuth2Redirect)
	}
}

// lookupOAuth2Flow returns the post-login redirect URL for an in-flight state
// without consuming it.
func lookupOAuth2Flow(ctx *zoox.Context, state string) (redirectURL string, ok bool) {
	// The flow cookie is authoritative when present; the session map is the
	// fallback for flows started by an older version (rolling upgrade).
	for _, flow := range readOAuth2FlowCookie(ctx) {
		if flow.State == state {
			return flow.Redirect, true
		}
	}
	for _, flow := range readOAuth2Flows(ctx) {
		if flow.State == state {
			return flow.Redirect, true
		}
	}

	// Legacy fallback for flows started before this version.
	if ctx.Session().Get(sessOAuth2State) == state {
		return ctx.Session().Get(sessOAuth2Redirect), true
	}

	return "", false
}

// takeOAuth2Flow consumes an in-flight flow (called after a successful login).
func takeOAuth2Flow(ctx *zoox.Context, state string) (redirectURL string, ok bool) {
	redirectURL, ok = lookupOAuth2Flow(ctx, state)
	if !ok {
		return "", false
	}

	if cookieFlows := readOAuth2FlowCookie(ctx); len(cookieFlows) > 0 {
		writeOAuth2FlowCookie(ctx, removeOAuth2Flow(cookieFlows, state))
	}

	flows := readOAuth2Flows(ctx)
	if len(flows) > 0 {
		writeOAuth2Flows(ctx, removeOAuth2Flow(flows, state))
	}

	if ctx.Session().Get(sessOAuth2State) == state {
		ctx.Session().Del(sessOAuth2State)
		ctx.Session().Del(sessOAuth2Redirect)
	}

	return redirectURL, true
}

// clampOAuth2RedirectURL bounds the URL stored in the session cookie. Over-long
// URLs keep their path (so the user still lands on the right page) but drop the
// query/fragment; when the path itself is too long the redirect falls back to "/".
func clampOAuth2RedirectURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/"
	}
	if len(raw) <= maxOAuth2FlowRedirectURLBytes {
		return raw
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "/"
	}
	u.RawQuery = ""
	u.Fragment = ""
	if trimmed := u.String(); len(trimmed) <= maxOAuth2FlowRedirectURLBytes {
		return trimmed
	}
	return "/"
}

// pruneOAuth2Flows bounds the flow list by both entry count and JSON size,
// evicting the oldest entries first and always keeping the newest (the one just
// stored). The session is a client-side cookie and browsers reject values over
// ~4KB, which would silently break every callback.
func pruneOAuth2Flows(flows []oauth2Flow) []oauth2Flow {
	for len(flows) > 1 && (len(flows) > maxOAuth2Flows || oauth2FlowsSize(flows) > maxOAuth2FlowsBytes) {
		flows = flows[1:]
	}
	return flows
}

func oauth2FlowsSize(flows []oauth2Flow) int {
	b, err := json.Marshal(flows)
	if err != nil {
		return 0
	}
	return len(b)
}

// oauth2Flow is one in-flight login: the CSRF state and the URL to return to.
// It is serialized as [state, redirect] so the list keeps insertion order
// (oldest first), which lets pruning evict the oldest flow deterministically.
type oauth2Flow struct {
	State    string
	Redirect string
}

func (f oauth2Flow) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]string{f.State, f.Redirect})
}

func (f *oauth2Flow) UnmarshalJSON(b []byte) error {
	var pair [2]string
	if err := json.Unmarshal(b, &pair); err != nil {
		return err
	}
	f.State, f.Redirect = pair[0], pair[1]
	return nil
}

// oauth2SessionUser is the subset of the provider profile persisted in the
// client-side session cookie. It covers what BuildConnectJWT injects and
// deliberately drops permissions/groups arrays to keep the cookie small.
type oauth2SessionUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

// marshalOAuth2SessionUser serializes the user profile for the session cookie,
// falling back to a minimal identity when the profile is unexpectedly large.
func marshalOAuth2SessionUser(user *gozooxoauth2.User) string {
	if user == nil {
		return ""
	}

	su := oauth2SessionUser{
		ID:       user.ID,
		Username: user.Username,
		Email:    user.Email,
		Nickname: user.Nickname,
		Avatar:   user.Avatar,
	}

	b, err := json.Marshal(su)
	if err != nil {
		return ""
	}
	if len(b) > maxOAuth2UserJSONBytes {
		// Drop the (largest, non-essential) presentation fields.
		b, err = json.Marshal(oauth2SessionUser{ID: su.ID, Username: su.Username, Email: su.Email})
		if err != nil {
			return ""
		}
	}
	return string(b)
}

// deleteOAuth2SessionCookie deletes the gateway session cookie with a single tiny
// Set-Cookie header. This is what makes an oversized session self-heal without an
// ingress restart: the browser accepts the deletion (unlike the oversized value
// it had been rejecting), so the next login can persist its CSRF state again.
func deleteOAuth2SessionCookie(ctx *zoox.Context) {
	name := strings.TrimSpace(ctx.App.Config.Session.Key)
	if name == "" {
		name = "gsession"
	}
	path := strings.TrimSpace(ctx.App.Config.Session.Path)
	if path == "" {
		path = "/"
	}
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// isOAuth2CallbackPath reports whether the request path is the OAuth2 callback.
// The default callback path is always accepted (so in-flight logins survive a
// redirect_url change); a custom redirect_url path is accepted as well.
func isOAuth2CallbackPath(path string, cfg *OAuth2Auth) bool {
	if sameOAuth2CallbackPath(path, oauth2CallbackPath) {
		return true
	}
	return sameOAuth2CallbackPath(path, oauth2CallbackPathFor(cfg))
}

// sameOAuth2CallbackPath compares two callback paths, tolerating a trailing slash
// (providers/proxies sometimes normalise it).
func sameOAuth2CallbackPath(a, b string) bool {
	if a == b {
		return true
	}
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// oauth2CallbackPathFor derives the callback path from the configured
// redirect_url. It returns the default path when redirect_url is empty or has no
// usable path.
func oauth2CallbackPathFor(cfg *OAuth2Auth) string {
	raw := strings.TrimSpace(cfg.RedirectURL)
	if raw == "" {
		return oauth2CallbackPath
	}

	u, err := url.Parse(raw)
	if err != nil {
		return oauth2CallbackPath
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

func readOAuth2Flows(ctx *zoox.Context) []oauth2Flow {
	raw := ctx.Session().Get(sessOAuth2Flows)
	if raw == "" {
		return nil
	}

	var flows []oauth2Flow
	if err := json.Unmarshal([]byte(raw), &flows); err == nil {
		return flows
	}

	// Legacy format: a JSON map {state: redirect} written by older versions.
	var legacy map[string]string
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil || legacy == nil {
		return nil
	}
	for state, redirect := range legacy {
		flows = append(flows, oauth2Flow{State: state, Redirect: redirect})
	}
	return flows
}

func writeOAuth2Flows(ctx *zoox.Context, flows []oauth2Flow) {
	if len(flows) == 0 {
		ctx.Session().Del(sessOAuth2Flows)
		return
	}
	b, err := json.Marshal(flows)
	if err != nil {
		ctx.Session().Del(sessOAuth2Flows)
		return
	}
	ctx.Session().Set(sessOAuth2Flows, string(b))
}

// newOAuth2Client creates a go-zoox/oauth2 client from the ingress config.
func (s *Service) newOAuth2Client(ctx *zoox.Context, cfg *OAuth2Auth) (gozooxoauth2.Client, error) {
	if !supportedOAuth2Providers[cfg.Provider] {
		return nil, fmt.Errorf("unsupported oauth2 provider: %s", cfg.Provider)
	}

	redirectURL := cfg.RedirectURL
	if redirectURL == "" {
		// Auto-generate redirect URL from the current request. Honor a TLS-terminating
		// reverse proxy via X-Forwarded-Proto (same heuristic as HTTP->HTTPS redirects),
		// so multi-replica deployments behind an LB register the correct https callback.
		scheme := requestScheme(ctx.Request)
		redirectURL = fmt.Sprintf("%s://%s%s", scheme, ctx.Host(), oauth2CallbackPath)
	}

	scopes := cfg.Scopes
	if len(scopes) == 0 {
		scopes = defaultOAuth2Scopes[cfg.Provider]
	}
	scope := strings.Join(scopes, " ")
	oauth2Cfg := &gozooxoauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURI:  redirectURL,
		Scope:        scope,
		BaseURL:      oauth2url.Effective(cfg.Provider, cfg.BaseURL),
	}

	return create.Create(cfg.Provider, oauth2Cfg)
}

// requestScheme reports whether the inbound request is HTTPS, honoring a
// TLS-terminating reverse proxy via X-Forwarded-Proto (same heuristic as the
// HTTP->HTTPS redirect logic elsewhere in ingress).
func requestScheme(req *http.Request) string {
	if req.TLS != nil {
		return "https"
	}
	if strings.EqualFold(strings.TrimSpace(req.Header.Get("X-Forwarded-Proto")), "https") {
		return "https"
	}
	return "http"
}

// ---------------------------------------------------------------------------
// Connect headers (JWT injection) — used when connect.enabled is true.
// ---------------------------------------------------------------------------

// BuildConnectJWT signs the OAuth2 user into an X-Connect-Token JWT.
func (s *Service) BuildConnectJWT(user *gozooxoauth2.User) (string, error) {
	jwtCfg := s.Auth.OAuth2.Connect.JWT
	alg := strings.ToUpper(jwtCfg.Algorithm)
	if alg == "" {
		alg = "HS256"
	}

	expiresIn := jwtCfg.ExpiresIn
	if expiresIn == "" {
		expiresIn = "5m"
	}
	dur, err := time.ParseDuration(expiresIn)
	if err != nil {
		return "", fmt.Errorf("invalid jwt expires_in: %w", err)
	}

	now := time.Now()
	j := jwt.New(jwtCfg.Secret, &jwt.Options{
		Algorithm: alg,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(dur).Unix(),
	})

	token, err := j.Sign(map[string]interface{}{
		"id":       user.ID,
		"username": user.Username,
		"email":    user.Email,
		"nickname": user.Nickname,
		"avatar":   user.Avatar,
	})
	if err != nil {
		return "", fmt.Errorf("failed to sign connect jwt: %w", err)
	}

	return token, nil
}

// InjectConnectHeaders reads the OAuth2 user from the session, builds a JWT,
// and injects X-Connect-Token and X-Connect-Timestamp into the incoming request
// headers so the upstream service can identify the authenticated user.
func (s *Service) InjectConnectHeaders(ctx *zoox.Context) error {
	userJSON := ctx.Session().Get(sessOAuth2User)
	if userJSON == "" {
		return fmt.Errorf("no oauth2 user in session")
	}

	var user gozooxoauth2.User
	if err := json.Unmarshal([]byte(userJSON), &user); err != nil {
		return fmt.Errorf("failed to parse oauth2 user from session: %w", err)
	}

	token, err := s.BuildConnectJWT(&user)
	if err != nil {
		return err
	}

	ctx.Request.Header.Set("X-Connect-Token", token)
	ctx.Request.Header.Set("X-Connect-Timestamp", fmt.Sprintf("%d", time.Now().UnixMilli()))

	return nil
}

// generateRandomState creates a cryptographically random string for CSRF protection.
func generateRandomState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
