import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { api, type AuthConfigView, type AuthUser } from '../api/client'
import {
  AUTH_REQUIRED_EVENT,
  isAuthenticationChallenge,
  redirectToLoginOnce,
} from '../lib/authChallenge'

type AuthState = {
  loading: boolean
  config: AuthConfigView | null
  user: AuthUser | null
  error: string | null
  refresh: () => Promise<void>
  login: (username: string, password: string) => Promise<void>
  logout: () => Promise<void>
  startOAuth: (redirect?: string) => void
}

const AuthContext = createContext<AuthState | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [loading, setLoading] = useState(true)
  const [config, setConfig] = useState<AuthConfigView | null>(null)
  const [user, setUser] = useState<AuthUser | null>(null)
  const [error, setError] = useState<string | null>(null)
  const inFlight = useRef(false)

  const refresh = useCallback(async () => {
    if (inFlight.current) return
    inFlight.current = true
    setLoading(true)
    setError(null)
    try {
      const next = await api.authConfig()
      setConfig(next)
      setUser(next.authenticated ? next.user ?? null : null)
    } catch (err) {
      setUser(null)
      setConfig(null)
      if (isAuthenticationChallenge(err)) {
        // The gateway answered 401 instead of redirecting the fetch to the
        // login page. Navigate the whole page so the normal browser redirect
        // flow runs and returns to this URL after login (at most once per
        // guard window, so a blocked cookie can never bounce forever).
        if (redirectToLoginOnce()) return
        setError('登录状态已失效，请重新登录后重试。')
      } else {
        // Never downgrade a failed config check into "no auth required" — that
        // made the SPA render and poll every API while unauthenticated, which
        // is how the authorization loop started.
        setError(err instanceof Error ? err.message : String(err))
      }
    } finally {
      inFlight.current = false
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void refresh()
  }, [refresh])

  // A 401 from a later API call (session expired while the page is open) goes
  // through the same challenge handling instead of leaving polling pages stuck.
  useEffect(() => {
    const onAuthRequired = () => {
      void refresh()
    }
    window.addEventListener(AUTH_REQUIRED_EVENT, onAuthRequired)
    return () => window.removeEventListener(AUTH_REQUIRED_EVENT, onAuthRequired)
  }, [refresh])

  const login = useCallback(async (username: string, password: string) => {
    const result = await api.authLogin(username, password)
    setUser(result.user)
    setError(null)
    setConfig((prev) =>
      prev
        ? { ...prev, authenticated: true, user: result.user }
        : { type: 'none', authenticated: true, user: result.user },
    )
  }, [])

  const logout = useCallback(async () => {
    await api.authLogout()
    setUser(null)
    setConfig((prev) =>
      prev ? { ...prev, authenticated: false, user: undefined } : { type: 'none', authenticated: false },
    )
  }, [])

  const startOAuth = useCallback(
    (redirect = '/') => {
      const base = config?.oauth_login_url || '/api/v1/auth/oauth/login'
      window.location.assign(`${base}?redirect=${encodeURIComponent(redirect)}`)
    },
    [config],
  )

  const value = useMemo(
    () => ({ loading, config, user, error, refresh, login, logout, startOAuth }),
    [loading, config, user, error, refresh, login, logout, startOAuth],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth() {
  const ctx = useContext(AuthContext)
  if (!ctx) {
    throw new Error('useAuth must be used within AuthProvider')
  }
  return ctx
}
