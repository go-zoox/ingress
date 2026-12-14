// Authentication challenge helpers shared by the API client and AuthContext.
//
// Background (authorization-loop incident): when the OAuth2 session is gone the
// gateway used to answer a fetch()/XHR with 302 to the identity provider. The
// fetch silently followed it, ended up on the HTML login page (or failed with a
// cross-origin error), and the SPA kept running and polling its API. Today the
// gateway returns 401 JSON for API callers; the console detects that challenge
// and navigates the *whole page* to the login flow once, so the browser lands
// back on the current URL after login instead of looping in the background.

/** Error shape exposed by the API client for authentication challenges. */
export type AuthChallengeErrorLike = {
  status?: unknown
  nonJson?: unknown
}

/**
 * isAuthenticationChallenge reports whether an error from api.authConfig()/any
 * API call means "the session is not (or no longer) authenticated", as opposed
 * to a genuine server/network failure.
 */
export function isAuthenticationChallenge(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const like = error as AuthChallengeErrorLike
  if (like.status === 401) return true
  // A 200 HTML page where a JSON envelope was expected: an old gateway (or a
  // redirect-following fetch) landed on the login page instead of the API.
  return like.nonJson === true
}

/** Minimum time between two automatic full-page login redirects. */
export const AUTH_REDIRECT_GUARD_MS = 15_000
export const AUTH_REDIRECT_STORAGE_KEY = 'ingress.auth.redirect_at'

/**
 * shouldRedirectToLogin guards against a tight redirect loop (for example when
 * cookies are blocked so the login never sticks): the automatic navigation is
 * allowed at most once per guard window.
 */
export function shouldRedirectToLogin(
  now: number,
  lastAttemptAt: number,
  guardMs: number = AUTH_REDIRECT_GUARD_MS,
): boolean {
  if (!Number.isFinite(lastAttemptAt) || lastAttemptAt <= 0) return true
  return now - lastAttemptAt >= guardMs
}

/**
 * redirectToLoginOnce navigates the whole page to the current URL (which makes
 * the gateway run the normal browser redirect flow and return here after
 * login), at most once per guard window. Returns true when a navigation was
 * started.
 */
export function redirectToLoginOnce(now: number = Date.now()): boolean {
  try {
    const raw = window.sessionStorage.getItem(AUTH_REDIRECT_STORAGE_KEY)
    const last = raw ? Number(raw) : 0
    if (!shouldRedirectToLogin(now, last)) return false
    window.sessionStorage.setItem(AUTH_REDIRECT_STORAGE_KEY, String(now))
  } catch {
    // sessionStorage unavailable (privacy mode / sandbox): still try once.
  }
  const current = `${window.location.pathname}${window.location.search}`
  window.location.assign(current || '/')
  return true
}

/** Event dispatched by the API client on a 401 so the auth layer can react. */
export const AUTH_REQUIRED_EVENT = 'ingress:auth-required'

export function notifyAuthenticationRequired(): void {
  if (typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent(AUTH_REQUIRED_EVENT))
}
