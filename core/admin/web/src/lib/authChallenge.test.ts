import { describe, expect, it } from 'vitest'
import {
  AUTH_REDIRECT_GUARD_MS,
  isAuthenticationChallenge,
  shouldRedirectToLogin,
} from './authChallenge'

describe('isAuthenticationChallenge', () => {
  it('treats a 401 API error as an authentication challenge', () => {
    expect(isAuthenticationChallenge({ status: 401 })).toBe(true)
  })

  it('does not treat a 403 as a challenge (authenticated but not allowed)', () => {
    expect(isAuthenticationChallenge({ status: 403 })).toBe(false)
  })

  it('treats a non-JSON 2xx page (login page after a followed redirect) as a challenge', () => {
    expect(isAuthenticationChallenge({ status: 200, nonJson: true })).toBe(true)
  })

  it('does not treat plain server failures as a challenge', () => {
    expect(isAuthenticationChallenge({ status: 500 })).toBe(false)
    expect(isAuthenticationChallenge({ status: 502 })).toBe(false)
    expect(isAuthenticationChallenge(new Error('network down'))).toBe(false)
    expect(isAuthenticationChallenge(null)).toBe(false)
    expect(isAuthenticationChallenge('boom')).toBe(false)
  })
})

describe('shouldRedirectToLogin', () => {
  it('allows the first redirect when no previous attempt was recorded', () => {
    expect(shouldRedirectToLogin(1_000_000, 0)).toBe(true)
    expect(shouldRedirectToLogin(1_000_000, Number.NaN)).toBe(true)
  })

  it('blocks a second redirect inside the guard window', () => {
    const now = 1_000_000
    expect(shouldRedirectToLogin(now, now - 1_000, AUTH_REDIRECT_GUARD_MS)).toBe(false)
    expect(shouldRedirectToLogin(now, now - AUTH_REDIRECT_GUARD_MS + 1, AUTH_REDIRECT_GUARD_MS)).toBe(false)
  })

  it('allows a redirect again once the guard window has passed', () => {
    const now = 1_000_000
    expect(shouldRedirectToLogin(now, now - AUTH_REDIRECT_GUARD_MS, AUTH_REDIRECT_GUARD_MS)).toBe(true)
    expect(shouldRedirectToLogin(now, now - AUTH_REDIRECT_GUARD_MS - 1, AUTH_REDIRECT_GUARD_MS)).toBe(true)
  })
})
