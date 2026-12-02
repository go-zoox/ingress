import { describe, expect, it } from 'vitest'
import { backendToForm, formToBackend } from './configEntities'

describe('configEntities oauth2 base_url roundtrip', () => {
  it('roundtrips a doreamon base url through the backend form', () => {
    const original = {
      type: 'proxy',
      service: {
        auth: {
          type: 'oauth2',
          oauth2: {
            provider: 'doreamon',
            client_id: 'client-id',
            client_secret: 'client-secret',
            base_url: 'https://login.yss.example.com',
          },
        },
      },
    }

    const form = backendToForm(original)
    expect(form.auth_type).toBe('oauth2')
    expect(form.auth_oauth2_provider).toBe('doreamon')
    expect(form.auth_oauth2_base_url).toBe('https://login.yss.example.com')

    const out = formToBackend(form, original) as {
      service: { auth: { oauth2: Record<string, unknown> } }
    }
    expect(out.service.auth.oauth2).toEqual({
      provider: 'doreamon',
      client_id: 'client-id',
      client_secret: 'client-secret',
      base_url: 'https://login.yss.example.com',
    })
  })

  it('omits base_url when the form leaves it empty (legacy behavior)', () => {
    const original = {
      type: 'proxy',
      service: {
        auth: {
          type: 'oauth2',
          oauth2: {
            provider: 'doreamon',
            client_id: 'client-id',
            client_secret: 'client-secret',
          },
        },
      },
    }

    const form = backendToForm(original)
    expect(form.auth_oauth2_base_url).toBe('')

    const out = formToBackend(form, original) as {
      service: { auth: { oauth2: Record<string, unknown> } }
    }
    expect(out.service.auth.oauth2).toEqual({
      provider: 'doreamon',
      client_id: 'client-id',
      client_secret: 'client-secret',
    })
  })

  it('trims the base url before writing it back to the config', () => {
    const form = backendToForm({
      type: 'proxy',
      service: { auth: { type: 'oauth2', oauth2: { provider: 'auth0' } } },
    })
    form.auth_oauth2_base_url = '  https://acme.auth0.com/  '

    const out = formToBackend(form, { type: 'proxy', service: {} }) as {
      service: { auth: { oauth2: Record<string, unknown> } }
    }
    expect(out.service.auth.oauth2.base_url).toBe('https://acme.auth0.com/')
  })
})
