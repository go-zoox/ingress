import { describe, expect, it } from 'vitest'
import {
  backendSaveDisabled,
  backendToForm,
  emptyBackendForm,
  formToBackend,
  formToPath,
  headersRemoveFormValidation,
  pathToForm,
  serviceRequestConfigured,
} from './configEntities'

function yamlBackendWithRemovals(remove: string[], headers?: Record<string, string>) {
  return {
    type: 'service',
    service: {
      name: 'backend.internal',
      port: 8080,
      request: {
        ...(headers ? { headers } : {}),
        headers_remove: remove,
      },
    },
  }
}

describe('configEntities request.headers_remove read', () => {
  it('reads the YAML list into the form field', () => {
    const form = backendToForm(
      yamlBackendWithRemovals(['X-Forwarded-For', 'x-real-ip', ' Cookie ']),
    )
    expect(form.service_request_headers_remove).toEqual(['X-Forwarded-For', 'x-real-ip', 'Cookie'])
    // The sibling KV list is untouched.
    expect(form.service_request_headers).toEqual([{ key: '', value: '' }])
  })

  it('defaults to an empty list for routes without the key', () => {
    const form = backendToForm(yamlBackendWithRemovals([]))
    expect(form.service_request_headers_remove).toEqual([])
  })

  it('maps path-level backends too', () => {
    const path = pathToForm({
      path: '/api',
      backend: yamlBackendWithRemovals(['X-Real-IP']),
    })
    expect(path.service_request_headers_remove).toEqual(['X-Real-IP'])
  })
})

describe('configEntities request.headers_remove write', () => {
  it('writes a normalized array back to YAML', () => {
    const original = yamlBackendWithRemovals(['X-Forwarded-For'])
    const form = backendToForm(original)
    const next = formToBackend(form, original)
    expect((next.service as Record<string, unknown>).request).toMatchObject({
      headers_remove: ['X-Forwarded-For'],
    })
  })

  it('canonicalizes, trims, drops empty rows and dedupes on save', () => {
    const form = emptyBackendForm()
    form.service_request_headers_remove = [
      ' x-forwarded-for ',
      'X-Forwarded-For',
      '',
      'true-client-ip',
    ]
    const request = (formToBackend(form).service as Record<string, unknown>).request as Record<string, unknown>
    expect(request.headers_remove).toEqual(['X-Forwarded-For', 'True-Client-IP'])
  })

  it('omits the key for untouched routes (no headers_remove: [])', () => {
    const next = formToBackend(emptyBackendForm())
    expect(next.service).toEqual({
      name: 'backend.internal',
      port: 8080,
    })
    expect('request' in (next.service as Record<string, unknown>)).toBe(false)
  })

  it('drops a previously saved key when the editor list is emptied', () => {
    const original = yamlBackendWithRemovals(['X-Forwarded-For'])
    const form = backendToForm(original)
    form.service_request_headers_remove = []
    const next = formToBackend(form, original)
    const request = (next.service as Record<string, unknown>).request
    expect(request).toBeUndefined()
  })

  it('round-trips path backends without losing headers_remove', () => {
    const original = {
      path: '/api',
      backend: yamlBackendWithRemovals(['X-Forwarded-For', 'X-Real-IP']),
    }
    const form = pathToForm(original)
    const next = formToPath(form, original)
    expect((next.backend as Record<string, unknown>).service).toMatchObject({
      request: { headers_remove: ['X-Forwarded-For', 'X-Real-IP'] },
    })
  })

  it('keeps other request settings alongside headers_remove', () => {
    const form = emptyBackendForm()
    form.service_request_headers_remove = ['X-Forwarded-For']
    form.service_request_delay = 250
    const request = (formToBackend(form).service as Record<string, unknown>).request as Record<string, unknown>
    expect(request).toEqual({ headers_remove: ['X-Forwarded-For'], delay: 250 })
  })
})

describe('configEntities request.headers_remove form state', () => {
  it('marks the upstream section as configured', () => {
    const form = emptyBackendForm()
    expect(serviceRequestConfigured(form)).toBe(false)
    form.service_request_headers_remove = ['X-Forwarded-For']
    expect(serviceRequestConfigured(form)).toBe(true)
  })
})

describe('configEntities request.headers_remove validation', () => {
  it('accepts a valid list', () => {
    const form = emptyBackendForm()
    form.service_request_headers_remove = ['X-Forwarded-For', 'X-Real-IP']
    expect(headersRemoveFormValidation(form)).toEqual([])
    expect(backendSaveDisabled(form)).toBe(false)
  })

  it('blocks saving on Host / duplicates / invalid names', () => {
    const host = emptyBackendForm()
    host.service_request_headers_remove = ['Host']
    expect(backendSaveDisabled(host)).toBe(true)

    const duplicate = emptyBackendForm()
    duplicate.service_request_headers_remove = ['X-Forwarded-For', 'x-forwarded-for']
    expect(backendSaveDisabled(duplicate)).toBe(true)

    const invalid = emptyBackendForm()
    invalid.service_request_headers_remove = ['X Foo']
    expect(backendSaveDisabled(invalid)).toBe(true)
  })

  it('blocks saving when a name is also in the sibling request.headers list', () => {
    const form = emptyBackendForm()
    form.service_request_headers = [{ key: 'X-Real-IP', value: '203.0.113.9' }]
    form.service_request_headers_remove = ['x-real-ip']
    const issues = headersRemoveFormValidation(form)
    expect(issues).toHaveLength(1)
    expect(issues[0].message).toBe('同层 headers 与 headers_remove 不能同时包含 X-Real-IP')
    expect(backendSaveDisabled(form)).toBe(true)

    // Removing the sibling header row clears the conflict / unblocks saving.
    form.service_request_headers = [{ key: '', value: '' }]
    expect(backendSaveDisabled(form)).toBe(false)
  })

  it('does not block saving for warning-level issues', () => {
    const form = emptyBackendForm()
    form.service_request_headers_remove = ['Content-Length']
    expect(backendSaveDisabled(form)).toBe(false)
  })
})
