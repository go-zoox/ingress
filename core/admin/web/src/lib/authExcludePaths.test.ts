import { describe, expect, it } from 'vitest'
import {
  autoInferenceLabel,
  buildAuthYAML,
  callbackPathFromURL,
  compileEntry,
  countIssues,
  effectiveMatchType,
  evaluateEntries,
  hasErrorIssues,
  inferMatchType,
  isCanonicalPath,
  matches,
  matchesEverything,
  prefixOf,
  resolveCallbackPaths,
  typeLabel,
  validateEntries,
  yamlScalar,
  type AuthExcludePathForm,
} from './authExcludePaths'

function issueCodes(entries: AuthExcludePathForm[], authEnabled: boolean | Parameters<typeof validateEntries>[1]) {
  return validateEntries(entries, authEnabled).errors.map((issue) => issue.code)
}

describe('authExcludePaths inferMatchType', () => {
  it('infers exact, prefix and regex from the auto table', () => {
    expect(inferMatchType('/healthz')).toBe('exact')
    expect(inferMatchType('/assets/')).toBe('prefix')
    expect(inferMatchType('/static/*')).toBe('prefix')
    expect(inferMatchType('^/api/v1/webhook/.*$')).toBe('regex')
    expect(inferMatchType('/users/(\\d+)')).toBe('regex')
    expect(inferMatchType('/a+b')).toBe('regex')
    expect(inferMatchType('/a?b')).toBe('regex')
    expect(inferMatchType('/a[0-9]')).toBe('regex')
  })

  it('treats * as non-regex: only a trailing * is prefix shorthand', () => {
    expect(inferMatchType('/assets/*.css')).toBe('exact')
    expect(inferMatchType('/healthz*')).toBe('prefix')
    expect(inferMatchType('')).toBe('exact')
    expect(inferMatchType('  /assets/  ')).toBe('prefix')
  })

  it('respects explicit match types and resolves auto', () => {
    expect(effectiveMatchType({ match: '/assets/', match_type: 'auto' })).toBe('prefix')
    expect(effectiveMatchType({ match: '/assets/', match_type: 'exact' })).toBe('exact')
    expect(effectiveMatchType({ match: '/healthz', match_type: 'regex' })).toBe('regex')
    expect(prefixOf('/static/*')).toBe('/static/')
    expect(prefixOf('/static/')).toBe('/static/')
  })
})

describe('authExcludePaths compileEntry', () => {
  it('rejects empty entries', () => {
    const compiled = compileEntry({ match: '   ', match_type: 'auto' })
    expect(compiled.ok).toBe(false)
    if (!compiled.ok) {
      expect(compiled.code).toBe('empty')
      expect(compiled.error).toContain('不能为空')
    }
  })

  it('rejects invalid regexes', () => {
    const compiled = compileEntry({ match: '^/api/(.*$', match_type: 'auto' })
    expect(compiled.ok).toBe(false)
    if (!compiled.ok) expect(compiled.code).toBe('invalid_regex')
  })

  it('rejects non-canonical exact/prefix paths but allows regexes', () => {
    for (const match of ['healthz', '/a//b', '/a/../b', '/a/./b', '/a\\b', '/%2e/x']) {
      const compiled = compileEntry({ match, match_type: 'exact' })
      expect(compiled.ok, match).toBe(false)
      if (!compiled.ok) expect(compiled.code).toBe('invalid_path')
    }
    // auto inference sends backslash-bearing entries to the regex branch
    expect(compileEntry({ match: '/a\\b', match_type: 'auto' }).type).toBe('regex')
    expect(compileEntry({ match: '^//.*$', match_type: 'regex' }).ok).toBe(true)
    // query/fragment characters are rejected like the Go canonical guard
    expect(compileEntry({ match: '/a?b', match_type: 'exact' }).ok).toBe(false)
    expect(compileEntry({ match: '/a#b', match_type: 'exact' }).ok).toBe(false)
    // prefix canonicality is checked after the trailing * is stripped
    expect(compileEntry({ match: '/..*', match_type: 'auto' }).ok).toBe(false)
  })

  it('normalizes the bare * prefix shorthand to the root prefix', () => {
    const compiled = compileEntry({ match: '*', match_type: 'auto' })
    expect(compiled.ok).toBe(true)
    if (compiled.ok) {
      expect(compiled.type).toBe('prefix')
      expect(compiled.prefix).toBe('/')
    }
    expect(matchesEverything(compiled)).toBe(true)
  })

  it('strips the trailing * for prefix entries', () => {
    const compiled = compileEntry({ match: '/static/*', match_type: 'auto' })
    expect(compiled.ok).toBe(true)
    if (compiled.ok) {
      expect(compiled.type).toBe('prefix')
      expect(compiled.prefix).toBe('/static/')
    }
  })
})

describe('authExcludePaths matches', () => {
  const exact = compileEntry({ match: '/healthz', match_type: 'auto' })
  const prefix = compileEntry({ match: '/assets/', match_type: 'auto' })
  const regex = compileEntry({ match: '^/api/v1/webhook/.*$', match_type: 'auto' })

  it('matches exact, prefix and regex', () => {
    expect(matches(exact, '/healthz')).toBe(true)
    expect(matches(exact, '/healthz/')).toBe(false)
    expect(matches(prefix, '/assets/app.js')).toBe(true)
    expect(matches(prefix, '/assets')).toBe(false)
    expect(matches(regex, '/api/v1/webhook/github')).toBe(true)
    expect(matches(regex, '/api/v1/webhookX')).toBe(false)
  })

  it('fails closed on non-canonical request paths (server keeps auth)', () => {
    expect(isCanonicalPath('/healthz')).toBe(true)
    expect(isCanonicalPath('/')).toBe(true)
    expect(isCanonicalPath('//healthz')).toBe(false)
    expect(isCanonicalPath('/a/../healthz')).toBe(false)
    expect(isCanonicalPath('/healthz%2f')).toBe(false)
    expect(matches(exact, '//healthz')).toBe(false)
    expect(matches(prefix, '/assets/../healthz')).toBe(false)
    expect(matches(regex, '/api/v1/webhook/%2e%2e')).toBe(false)
    expect(matches({ ok: false, type: 'exact', match: 'x', code: 'empty', error: 'x' }, '/x')).toBe(false)
  })
})

describe('authExcludePaths evaluateEntries', () => {
  const entries: AuthExcludePathForm[] = [
    { match: '/healthz', match_type: 'auto' },
    { match: '^/api/v1/webhook/.*$', match_type: 'auto' },
  ]

  it('first match wins and reports the matched index (0-based)', () => {
    expect(evaluateEntries(entries, '/healthz')).toEqual({ status: 'excluded', index: 0 })
    expect(evaluateEntries(entries, '/api/v1/webhook/pay')).toEqual({
      status: 'excluded',
      index: 1,
    })
    expect(evaluateEntries(entries, '/private')).toEqual({ status: 'required', index: -1 })
    expect(evaluateEntries(entries, '//healthz')).toEqual({ status: 'required', index: -1 })
  })
})

describe('authExcludePaths validateEntries', () => {
  it('accepts a valid list', () => {
    const validation = validateEntries(
      [
        { match: '/healthz', match_type: 'auto' },
        { match: '/assets/', match_type: 'auto' },
      ],
      true,
    )
    expect(validation.errors).toEqual([])
    expect(hasErrorIssues(validation)).toBe(false)
    expect(countIssues(validation, 'error')).toBe(0)
  })

  it('reports empty, invalid path and invalid regex entries', () => {
    const codes = issueCodes(
      [
        { match: '  ', match_type: 'auto' },
        { match: 'healthz', match_type: 'auto' },
        { match: '^/api/(.*$', match_type: 'auto' },
      ],
      true,
    )
    expect(codes).toEqual(['empty', 'invalid_path', 'invalid_regex'])
  })

  it('reports duplicate entries by effective type + match', () => {
    const codes = issueCodes(
      [
        { match: '/healthz', match_type: 'auto' },
        { match: '/healthz', match_type: 'exact' },
      ],
      true,
    )
    expect(codes).toContain('duplicate')
    const validation = validateEntries(
      [
        { match: '/healthz', match_type: 'auto' },
        { match: '/healthz', match_type: 'exact' },
      ],
      true,
    )
    expect(validation.errors.some((issue) => issue.message.includes('第 1 条'))).toBe(true)
  })

  it('reports match-all prefixes and regexes', () => {
    expect(issueCodes([{ match: '/', match_type: 'prefix' }], true)).toContain('match_all')
    expect(issueCodes([{ match: '^/.*$', match_type: 'auto' }], true)).toContain('match_all')
    expect(issueCodes([{ match: '^.*$', match_type: 'auto' }], true)).toContain('match_all')
    expect(matchesEverything(compileEntry({ match: '/', match_type: 'prefix' }))).toBe(true)
    expect(matchesEverything(compileEntry({ match: '/', match_type: 'auto' }))).toBe(true)
    expect(matchesEverything(compileEntry({ match: '/static/', match_type: 'prefix' }))).toBe(false)
    expect(matchesEverything(compileEntry({ match: '/', match_type: 'exact' }))).toBe(false)
  })

  it('flags callback paths through trailing-slash variants (Go parity)', () => {
    expect(
      issueCodes([{ match: '/oauth2/callback/', match_type: 'exact' }], true),
    ).toContain('oauth2_callback')
    expect(
      issueCodes([{ match: '^/oauth2/callback/$', match_type: 'regex' }], true),
    ).toContain('oauth2_callback')
  })

  it('protects the default OAuth2 callback path', () => {
    expect(issueCodes([{ match: '/oauth2/callback', match_type: 'auto' }], true)).toContain(
      'oauth2_callback',
    )
    expect(issueCodes([{ match: '/oauth2/', match_type: 'auto' }], true)).toContain(
      'oauth2_callback',
    )
    expect(issueCodes([{ match: '/healthz', match_type: 'auto' }], true)).not.toContain(
      'oauth2_callback',
    )
  })

  it('protects callback paths derived from redirect URLs and explicit callbackPaths', () => {
    expect(
      issueCodes(
        [{ match: '/login/callback', match_type: 'exact' }],
        { authEnabled: true, redirectURLs: ['https://acme.example/login/callback'] },
      ),
    ).toContain('oauth2_callback')
    expect(
      issueCodes(
        [{ match: '/sso/cb', match_type: 'exact' }],
        { authEnabled: true, callbackPaths: ['/sso/cb'] },
      ),
    ).toContain('oauth2_callback')
    // Explicit callbackPaths replace the default list.
    expect(
      issueCodes(
        [{ match: '/oauth2/callback', match_type: 'exact' }],
        { authEnabled: true, callbackPaths: ['/sso/cb'] },
      ),
    ).not.toContain('oauth2_callback')
  })

  it('errors when auth is disabled but entries exist', () => {
    expect(issueCodes([{ match: '/healthz', match_type: 'auto' }], false)).toContain(
      'auth_disabled',
    )
    expect(issueCodes([], false)).toEqual([])
  })

  it('reports unknown match types', () => {
    const codes = issueCodes(
      [{ match: '/healthz', match_type: 'weird' as AuthExcludePathForm['match_type'] }],
      true,
    )
    expect(codes).toContain('unknown_match_type')
  })

  it('attaches the entry index to per-entry issues', () => {
    const validation = validateEntries(
      [{ match: '/ok', match_type: 'auto' }, { match: '/', match_type: 'prefix' }],
      true,
    )
    expect(validation.errors.find((issue) => issue.code === 'match_all')?.index).toBe(1)
    expect(validation.results[1]?.issues.map((issue) => issue.code)).toContain('match_all')
  })
})

describe('authExcludePaths callback paths', () => {
  it('derives callback paths from redirect URLs', () => {
    expect(callbackPathFromURL('')).toBe('/oauth2/callback')
    expect(callbackPathFromURL('/')).toBe('/oauth2/callback')
    expect(callbackPathFromURL('https://acme.example/')).toBe('/oauth2/callback')
    expect(callbackPathFromURL('https://acme.example/login/callback?x=1')).toBe('/login/callback')
    expect(callbackPathFromURL('/login/callback')).toBe('/login/callback')
    expect(callbackPathFromURL('login/callback')).toBe('/login/callback')
    // malformed URLs are skipped (matches Go's url.Parse failure path)
    expect(callbackPathFromURL('://bad')).toBe('')
    expect(resolveCallbackPaths(['://bad'])).toEqual(['/oauth2/callback'])
  })

  it('always includes the default callback and dedupes', () => {
    expect(resolveCallbackPaths()).toEqual(['/oauth2/callback'])
    expect(resolveCallbackPaths(['', null, undefined])).toEqual(['/oauth2/callback'])
    expect(
      resolveCallbackPaths(['https://a.example/oauth2/callback', 'https://a.example/sso/cb']),
    ).toEqual(['/oauth2/callback', '/sso/cb'])
  })
})

describe('authExcludePaths buildAuthYAML', () => {
  it('renders auto entries with the string shorthand and an inference comment', () => {
    expect(
      buildAuthYAML({
        exclude_paths: [
          { match: '/healthz', match_type: 'auto' },
          { match: '/assets/', match_type: 'auto' },
          { match: '^/api/v1/webhook/.*$', match_type: 'auto' },
        ],
      }),
    ).toBe(
      [
        '  exclude_paths:',
        '    - /healthz  # auto → 精确匹配',
        '    - /assets/  # auto → 前缀匹配',
        '    - ^/api/v1/webhook/.*$  # auto → 正则匹配',
      ].join('\n'),
    )
  })

  it('renders explicit match types as a mapping', () => {
    expect(
      buildAuthYAML({
        exclude_paths: [{ match: '/login/callback', match_type: 'exact' }],
      }),
    ).toBe(['  exclude_paths:', '    - match: /login/callback', '      match_type: exact'].join('\n'))
  })

  it('renders an empty list and skips empty rows', () => {
    expect(buildAuthYAML({ exclude_paths: [] })).toBe('  exclude_paths: []')
    expect(buildAuthYAML({})).toBe('  exclude_paths: []')
    expect(
      buildAuthYAML({
        exclude_paths: [
          { match: '   ', match_type: 'auto' },
          { match: ' /healthz ', match_type: 'auto' },
        ],
      }),
    ).toBe(['  exclude_paths:', '    - /healthz  # auto → 精确匹配'].join('\n'))
  })

  it('quotes unsafe YAML scalars', () => {
    expect(yamlScalar('')).toBe("''")
    expect(yamlScalar('#hash')).toBe("'#hash'")
    expect(yamlScalar('*')).toBe("'*'")
    expect(yamlScalar('true')).toBe("'true'")
    expect(yamlScalar('/healthz')).toBe('/healthz')
  })
})

describe('authExcludePaths labels', () => {
  it('labels resolved types and auto inference', () => {
    expect(typeLabel('exact')).toBe('精确匹配')
    expect(autoInferenceLabel({ match: '/assets/', match_type: 'auto' })).toBe('自动 → 前缀匹配')
    expect(autoInferenceLabel({ match: '^/api/.*$', match_type: 'auto' })).toBe('自动 → 正则匹配')
  })
})
