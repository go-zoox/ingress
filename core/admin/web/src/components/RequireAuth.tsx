import { useEffect, useState } from 'react'
import { Navigate, Outlet, useLocation } from 'react-router-dom'
import { PageLoading } from '../components/PageLoading'
import { useAuth } from '../context/AuthContext'

export function RequireAuth() {
  const { loading, config, error, refresh } = useAuth()
  const location = useLocation()
  const [oauthStarted, setOauthStarted] = useState(false)

  useEffect(() => {
    if (loading || !config || config.authenticated) return
    if (config.type === 'oauth' && !oauthStarted) {
      setOauthStarted(true)
      const redirect = `${location.pathname}${location.search}`
      window.location.assign(
        `${config.oauth_login_url || '/api/v1/auth/oauth/login'}?redirect=${encodeURIComponent(redirect || '/')}`,
      )
    }
  }, [loading, config, location.pathname, location.search, oauthStarted])

  if (loading) {
    return <PageLoading label="正在验证登录状态…" />
  }

  if (error) {
    // A failed auth-config check must never fall through to the app: rendering
    // the console while unauthenticated makes every page poll its API again.
    return (
      <div className="login-page">
        <div className="login-card panel">
          <div className="login-brand">
            <h1>Ingress Console</h1>
            <p>无法验证登录状态</p>
          </div>
          <p className="err">{error}</p>
          <button type="button" className="btn btn-primary login-submit" onClick={() => void refresh()}>
            重试
          </button>
        </div>
      </div>
    )
  }

  if (!config) {
    return <PageLoading label="正在跳转到登录页…" />
  }

  if (config.type === 'none' || config.authenticated) {
    return <Outlet />
  }

  if (config.type === 'oauth') {
    return <PageLoading label="正在跳转到第三方登录…" />
  }

  return <Navigate to="/login" replace state={{ from: location.pathname }} />
}
