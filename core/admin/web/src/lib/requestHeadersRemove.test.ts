import { describe, expect, it } from 'vitest'
import {
  FORWARDING_HEADERS,
  HEADERS_REMOVE_PRESETS,
  applyPreset,
  canonicalHeaderName,
  hasHeadersRemoveErrors,
  normalizeHeadersRemove,
  validateHeadersRemove,
} from './requestHeadersRemove'

describe('canonicalHeaderName', () => {
  it('canonicalizes case like Go CanonicalMIMEHeaderKey', () => {
    expect(canonicalHeaderName('x-forwarded-for')).toBe('X-Forwarded-For')
    expect(canonicalHeaderName('X-REAL-IP')).toBe('X-Real-IP')
    expect(canonicalHeaderName('true-client-ip')).toBe('True-Client-IP')
    expect(canonicalHeaderName(' accept ')).toBe('Accept')
    expect(canonicalHeaderName('')).toBe('')
    expect(canonicalHeaderName('   ')).toBe('')
  })

  it('leaves invalid token names trimmed and otherwise untouched', () => {
    expect(canonicalHeaderName(' X Foo ')).toBe('X Foo')
    expect(canonicalHeaderName('X@Foo')).toBe('X@Foo')
  })
})

describe('normalizeHeadersRemove', () => {
  it('trims, canonicalizes, drops empty rows and dedupes case-insensitively', () => {
    expect(
      normalizeHeadersRemove([
        ' X-Forwarded-For ',
        'x-forwarded-for',
        '',
        '   ',
        'x-real-ip',
        'X-Real-IP',
        'Accept-Encoding',
      ]),
    ).toEqual(['X-Forwarded-For', 'X-Real-IP', 'Accept-Encoding'])
  })

  it('returns an empty array for null / non-list input', () => {
    expect(normalizeHeadersRemove(null)).toEqual([])
    expect(normalizeHeadersRemove(undefined)).toEqual([])
  })
})

describe('validateHeadersRemove', () => {
  it('accepts a valid list with no sibling-header conflicts', () => {
    expect(validateHeadersRemove(['X-Forwarded-For', 'X-Real-IP'])).toEqual([])
    expect(validateHeadersRemove(['Forwarded', 'Cookie', 'Accept-Encoding'])).toEqual([])
  })

  it('ignores empty rows', () => {
    expect(validateHeadersRemove(['', '   '])).toEqual([])
  })

  it('rejects names that are not RFC 7230 tokens', () => {
    const issues = validateHeadersRemove(['X Foo'])
    expect(issues).toHaveLength(1)
    expect(issues[0]).toMatchObject({ level: 'error', index: 0 })
    expect(issues[0].message).toContain('RFC 7230 token')
  })

  it('rejects Host with the rewrite hint (case-insensitive)', () => {
    const issues = validateHeadersRemove(['host'])
    expect(issues.some((issue) => issue.message === 'Host 请用上游 Host 重写（request.host.rewrite）而不是删除')).toBe(true)
    expect(hasHeadersRemoveErrors(issues)).toBe(true)
  })

  it('rejects duplicates case-insensitively and points at the later row', () => {
    const issues = validateHeadersRemove(['X-Forwarded-For', 'x-forwarded-for'])
    const duplicates = issues.filter((issue) => issue.message.includes('重复的请求头'))
    expect(duplicates).toHaveLength(1)
    expect(duplicates[0].index).toBe(1)
    expect(duplicates[0].message).toContain('X-Forwarded-For')
    expect(duplicates[0].message).toContain('第 1 行')
  })

  it('rejects a name that also appears in the sibling request.headers map', () => {
    const issues = validateHeadersRemove(['x-real-ip'], ['X-Real-IP', 'X-Env'])
    expect(issues).toHaveLength(1)
    expect(issues[0].message).toBe('同层 headers 与 headers_remove 不能同时包含 X-Real-IP')
    expect(issues[0].index).toBe(0)
  })

  it('emits a warning (not an error) for transport-managed headers', () => {
    const issues = validateHeadersRemove(['Content-Length'])
    expect(issues).toHaveLength(1)
    expect(issues[0].level).toBe('warning')
    expect(hasHeadersRemoveErrors(issues)).toBe(false)
  })

  it('reports every problem at once', () => {
    const issues = validateHeadersRemove(
      ['Host', 'Bad Name', 'X-Forwarded-For', 'x-forwarded-for'],
      ['x-forwarded-for'],
    )
    expect(issues.filter((issue) => issue.level === 'error')).toHaveLength(5)
  })
})

describe('applyPreset', () => {
  it('appends the forwarding preset without duplicates', () => {
    const merged = applyPreset(['x-forwarded-for'], 'forwarding')
    // Existing rows keep their position; missing preset names follow in preset order.
    expect(merged).toEqual([
      'X-Forwarded-For',
      'Forwarded',
      'X-Forwarded-Proto',
      'X-Forwarded-Host',
      'X-Forwarded-Port',
      'X-Forwarded-Target',
      'X-Real-IP',
      'True-Client-IP',
    ])
    expect(merged.filter((name) => name.toLowerCase() === 'x-forwarded-for')).toHaveLength(1)
    expect(new Set(merged)).toEqual(new Set(FORWARDING_HEADERS))
  })

  it('exposes the required presets with their header sets', () => {
    const byId = new Map(HEADERS_REMOVE_PRESETS.map((preset) => [preset.id, preset]))
    expect(byId.has('forwarding')).toBe(true)
    expect(byId.get('cookie')?.headers).toEqual(['Cookie'])
    expect(byId.get('accept-encoding')?.headers).toEqual(['Accept-Encoding'])
    expect(byId.get('forwarding')?.headers).toEqual([
      'Forwarded',
      'X-Forwarded-For',
      'X-Forwarded-Proto',
      'X-Forwarded-Host',
      'X-Forwarded-Port',
      'X-Forwarded-Target',
      'X-Real-IP',
      'True-Client-IP',
    ])
  })

  it('merges Cookie and Accept-Encoding presets in a normalized list', () => {
    expect(applyPreset([' cookie '], 'cookie')).toEqual(['Cookie'])
    expect(applyPreset(['Accept-Encoding', 'x-real-ip'], 'accept-encoding')).toEqual([
      'Accept-Encoding',
      'X-Real-IP',
    ])
  })

  it('accepts a preset object and ignores unknown ids', () => {
    const preset = HEADERS_REMOVE_PRESETS[1]
    expect(applyPreset([], preset)).toEqual(['Cookie'])
    expect(applyPreset(['X-Real-IP'], 'unknown' as never)).toEqual(['X-Real-IP'])
  })
})
