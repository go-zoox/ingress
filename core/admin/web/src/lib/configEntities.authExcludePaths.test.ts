import { describe, expect, it } from 'vitest'
import {
  authExcludeFormContext,
  authExcludeFormValidation,
  backendSaveDisabled,
  backendToForm,
  emptyBackendForm,
  emptyRuleForm,
  formToBackend,
  ruleSaveDisabled,
} from './configEntities'
import type { AuthExcludePathForm } from './authExcludePaths'

function basicAuthOriginal(excludePaths: unknown[]) {
  return {
    type: 'proxy',
    service: {
      name: 'backend.internal',
      port: 8080,
      auth: {
        type: 'basic',
        enabled: true,
        basic: { users: [{ username: 'alice', password: 'secret' }] },
        exclude_paths: excludePaths,
      },
    },
  }
}

function formWithServiceAuth(type: 'basic' | 'oauth2' = 'basic') {
  const form = emptyBackendForm()
  form.auth_type = type
  if (type === 'basic') {
    form.auth_basic_users = [{ username: 'alice', password: 'secret' }]
  } else {
    form.auth_oauth2_provider = 'github'
    form.auth_oauth2_client_id = 'client-id'
    form.auth_oauth2_client_secret = 'client-secret'
  }
  return form
}

describe('configEntities auth.exclude_paths read', () => {
  it('maps string shorthand to auto and mappings to legal match types', () => {
    const form = backendToForm(
      basicAuthOriginal([
        '/healthz',
        { match: '^/api/v1/webhook/.*$', match_type: 'REGEX' },
        { match: '/login/callback', match_type: 'exact' },
        { match: '/unknown', match_type: 'bogus' },
      ]),
    )
    expect(form.auth_exclude_paths).toEqual<AuthExcludePathForm[]>([
      { match: '/healthz', match_type: 'auto' },
      { match: '^/api/v1/webhook/.*$', match_type: 'regex' },
      { match: '/login/callback', match_type: 'exact' },
      { match: '/unknown', match_type: 'auto' },
    ])
    // Other auth fields are untouched.
    expect(form.auth_type).toBe('basic')
    expect(form.auth_enabled).toBe(true)
    expect(form.auth_basic_users).toEqual([{ username: 'alice', password: 'secret' }])
  })

  it('defaults to an empty list when the key is absent or null', () => {
    expect(backendToForm(basicAuthOriginal([])).auth_exclude_paths).toEqual([])
    const noAuth = backendToForm({ type: 'proxy', service: { name: 'x', port: 80 } })
    expect(noAuth.auth_exclude_paths).toEqual([])
    expect(noAuth.auth_type).toBe('')
    const nullPaths = backendToForm({
      type: 'proxy',
      service: { auth: { type: 'basic', exclude_paths: null } },
    })
    expect(nullPaths.auth_exclude_paths).toEqual([])
  })
})

describe('configEntities auth.exclude_paths write', () => {
  it('writes auto entries as strings and explicit entries as mappings', () => {
    const original = basicAuthOriginal([])
    const form = backendToForm(original)
    form.auth_exclude_paths = [
      { match: '/healthz', match_type: 'auto' },
      { match: '/readyz', match_type: 'auto' },
      { match: '/login/callback', match_type: 'exact' },
      { match: '^/api/v1/webhook/.*$', match_type: 'regex' },
    ]

    const out = formToBackend(form, original) as {
      service: { auth: Record<string, unknown> }
    }
    expect(out.service.auth.exclude_paths).toEqual([
      '/healthz',
      '/readyz',
      { match: '/login/callback', match_type: 'exact' },
      { match: '^/api/v1/webhook/.*$', match_type: 'regex' },
    ])
    // Other auth keys survive the rebuild.
    expect(out.service.auth.type).toBe('basic')
    expect(out.service.auth.enabled).toBe(true)
    expect(out.service.auth.basic).toEqual({ users: [{ username: 'alice', password: 'secret' }] })
  })

  it('does not auto-shorten an explicit exact entry that inference would call exact', () => {
    const form = formWithServiceAuth()
    form.auth_exclude_paths = [{ match: '/healthz', match_type: 'exact' }]
    const out = formToBackend(form) as { service: { auth: Record<string, unknown> } }
    expect(out.service.auth.exclude_paths).toEqual([{ match: '/healthz', match_type: 'exact' }])
  })

  it('removes the key when the list is cleared', () => {
    const original = basicAuthOriginal(['/healthz'])
    const form = backendToForm(original)
    expect(form.auth_exclude_paths).toHaveLength(1)
    form.auth_exclude_paths = []

    const out = formToBackend(form, original) as {
      service: { auth: Record<string, unknown> }
    }
    expect(out.service.auth).not.toHaveProperty('exclude_paths')
    expect(out.service.auth.type).toBe('basic')
  })

  it('trims rows and drops empty ones', () => {
    const form = formWithServiceAuth()
    form.auth_exclude_paths = [
      { match: ' /healthz ', match_type: 'auto' },
      { match: '   ', match_type: 'exact' },
    ]
    const out = formToBackend(form) as { service: { auth: Record<string, unknown> } }
    expect(out.service.auth.exclude_paths).toEqual(['/healthz'])
  })

  it('keeps oauth2 settings while adding exclude paths', () => {
    const original = {
      type: 'proxy',
      service: {
        auth: {
          type: 'oauth2',
          oauth2: {
            provider: 'doreamon',
            client_id: 'client-id',
            client_secret: 'client-secret',
            redirect_url: 'https://acme.example/login/callback',
            base_url: 'https://login.acme.example',
            scopes: ['openid', 'profile'],
          },
        },
      },
    }
    const form = backendToForm(original)
    form.auth_exclude_paths = [{ match: '/healthz', match_type: 'auto' }]
    const out = formToBackend(form, original) as {
      service: { auth: { oauth2: Record<string, unknown>; exclude_paths: unknown } }
    }
    expect(out.service.auth.exclude_paths).toEqual(['/healthz'])
    expect(out.service.auth.oauth2).toEqual({
      provider: 'doreamon',
      client_id: 'client-id',
      client_secret: 'client-secret',
      redirect_url: 'https://acme.example/login/callback',
      base_url: 'https://login.acme.example',
      scopes: ['openid', 'profile'],
    })
  })

  it('round-trips through backendToForm -> formToBackend -> backendToForm', () => {
    const form = formWithServiceAuth()
    form.auth_exclude_paths = [
      { match: '/healthz', match_type: 'auto' },
      { match: '/assets/', match_type: 'prefix' },
      { match: '^/api/v1/webhook/.*$', match_type: 'regex' },
    ]
    const backend = formToBackend(form)
    const again = backendToForm(backend)
    expect(again.auth_exclude_paths).toEqual(form.auth_exclude_paths)
  })

  it('drops exclude paths together with auth when the auth type is cleared', () => {
    const form = formWithServiceAuth()
    form.auth_exclude_paths = [{ match: '/healthz', match_type: 'auto' }]
    form.auth_type = ''
    const out = formToBackend(form) as { service: Record<string, unknown> }
    expect(out.service).not.toHaveProperty('auth')
  })
})

describe('configEntities auth.exclude_paths validation', () => {
  it('builds the callback path context from both redirect URLs', () => {
    const form = formWithServiceAuth('oauth2')
    form.auth_oauth2_redirect_url = 'https://acme.example/login/callback'
    form.auth_oidc_redirect_url = 'https://acme.example/sso/cb'
    const context = authExcludeFormContext(form)
    expect(context.authEnabled).toBe(true)
    expect(context.callbackPaths).toEqual([
      '/oauth2/callback',
      '/login/callback',
      '/sso/cb',
    ])
  })

  it('flags callback conflicts and disables saving', () => {
    const form = formWithServiceAuth('oauth2')
    form.auth_oauth2_redirect_url = 'https://acme.example/login/callback'
    form.auth_exclude_paths = [{ match: '/login/callback', match_type: 'exact' }]
    expect(
      authExcludeFormValidation(form).errors.map((issue) => issue.code),
    ).toContain('oauth2_callback')
    expect(backendSaveDisabled(form)).toBe(true)
  })

  it('flags invalid regexes and disables saving', () => {
    const form = formWithServiceAuth()
    form.auth_exclude_paths = [{ match: '^/api/(.*$', match_type: 'auto' }]
    expect(backendSaveDisabled(form)).toBe(true)
    expect(ruleSaveDisabled({ ...emptyRuleForm(), host: 'example.com', ...form })).toBe(true)
  })

  it('flags entries when auth is disabled', () => {
    const form = formWithServiceAuth()
    form.auth_enabled = false
    form.auth_exclude_paths = [{ match: '/healthz', match_type: 'auto' }]
    expect(
      authExcludeFormValidation(form).errors.map((issue) => issue.code),
    ).toContain('auth_disabled')
    expect(backendSaveDisabled(form)).toBe(true)
  })

  it('allows saving a valid list', () => {
    const form = formWithServiceAuth()
    form.auth_exclude_paths = [
      { match: '/healthz', match_type: 'auto' },
      { match: '/assets/', match_type: 'auto' },
    ]
    expect(authExcludeFormValidation(form).errors).toEqual([])
    expect(backendSaveDisabled(form)).toBe(false)
    expect(ruleSaveDisabled({ ...emptyRuleForm(), host: 'example.com', ...form })).toBe(false)
  })

  it('does not break save checks for non-service backends', () => {
    const handler = emptyBackendForm()
    handler.backend_type = 'handler'
    handler.auth_exclude_paths = [{ match: '^/broken(', match_type: 'regex' }]
    expect(backendSaveDisabled(handler)).toBe(false)

    const redirect = emptyBackendForm()
    redirect.backend_type = 'redirect'
    redirect.redirect_url = 'https://example.com'
    redirect.auth_exclude_paths = [{ match: '^/broken(', match_type: 'regex' }]
    expect(backendSaveDisabled(redirect)).toBe(false)
  })
})
