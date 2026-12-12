import { describe, expect, it } from 'vitest'
import {
  buildCompressionLayer,
  buildCompressionYAML,
  compressionFromDoc,
  compressionLayerBadge,
  compressionLayerFromDoc,
  compressionYamlSummary,
  effectiveCompressionMatchType,
  emptyCompressionLayerForm,
  inferCompressionMatchType,
  patchGlobalCompression,
  validateCompressionForm,
  type CompressionFormSlice,
  type CompressionLayerFormSlice,
  type CompressionUpstreamMode,
} from './compressionConfig'
import {
  emptyPathForm,
  emptyRuleForm,
  formToPath,
  formToRule,
  pathSaveDisabled,
  pathSummary,
  pathToForm,
  ruleSaveDisabled,
  ruleSummary,
  ruleToForm,
} from './configEntities'

function globalOn(overrides: Partial<CompressionFormSlice> = {}): CompressionFormSlice {
  return { ...compressionFromDoc({}), compression_enabled: 'on', ...overrides }
}

function layerOn(overrides: Partial<CompressionLayerFormSlice> = {}): CompressionLayerFormSlice {
  return { ...emptyCompressionLayerForm(), compression_override: true, ...overrides }
}

describe('compressionFromDoc (global layer)', () => {
  it('materializes the effective server defaults for an empty doc', () => {
    const form = compressionFromDoc({})
    expect(form.compression_enabled).toBe('off')
    expect(form.compression_algorithms).toEqual(['br', 'zstd', 'gzip', 'deflate'])
    expect(form.compression_levels).toEqual({ br: 4, zstd: 3, gzip: 5, deflate: 5 })
    expect(form.compression_min_size).toBe(1024)
    expect(form.compression_max_size).toBe(0)
    expect(form.compression_static_extensions).toEqual([
      '.html', '.htm', '.css', '.js', '.mjs', '.json', '.svg', '.map', '.txt', '.xml', '.wasm', '.webmanifest',
    ])
    expect(form.compression_static_extensions_empty).toBe(false)
    expect(form.compression_mime_types).toEqual([])
    expect(form.compression_exclude_paths).toEqual([])
    expect(form.compression_upstream_accept_encoding).toBe('passthrough')
  })

  it('reads a hand-written block, including scalar exclude_paths shorthand', () => {
    const form = compressionFromDoc({
      compression: {
        enabled: true,
        algorithms: ['gzip'],
        levels: { br: 6 },
        min_size: 2048,
        max_size: 4096,
        static_extensions: ['.css'],
        mime_types: ['text/plain'],
        exclude_paths: ['/api/', { match: '^/dl/.*$', match_type: 'regex' }],
        upstream_accept_encoding: 'prefer_identity',
      },
    })
    expect(form.compression_enabled).toBe('on')
    expect(form.compression_algorithms).toEqual(['gzip'])
    expect(form.compression_levels).toEqual({ br: 6, zstd: 3, gzip: 5, deflate: 5 })
    expect(form.compression_min_size).toBe(2048)
    expect(form.compression_max_size).toBe(4096)
    expect(form.compression_static_extensions).toEqual(['.css'])
    expect(form.compression_mime_types).toEqual(['text/plain'])
    expect(form.compression_exclude_paths).toEqual([
      { match: '/api/', match_type: 'auto' },
      { match: '^/dl/.*$', match_type: 'regexp' },
    ])
    expect(form.compression_upstream_accept_encoding).toBe('prefer_identity')
  })
})

describe('patchGlobalCompression', () => {
  it('omits the block when nothing is configured (defaults stay out of YAML)', () => {
    expect(patchGlobalCompression({}, compressionFromDoc({}))).toEqual({})
    expect(patchGlobalCompression({ general: { a: 1 } }, compressionFromDoc({}))).toEqual({
      general: { a: 1 },
    })
  })

  it('writes only enabled: true when the user just turns it on', () => {
    expect(patchGlobalCompression({}, globalOn())).toEqual({ compression: { enabled: true } })
  })

  it('writes non-default fields and diffs levels against the built-in defaults', () => {
    const form = globalOn({
      compression_algorithms: ['zstd', 'br'],
      compression_levels: { br: 6 },
      compression_min_size: 2048,
      compression_max_size: 4096,
      compression_static_extensions: ['.css', '.js'],
      compression_mime_types: ['text/plain'],
      compression_exclude_paths: [
        { match: '/api/', match_type: 'auto' },
        { match: '^/dl/.*$', match_type: 'regexp' },
      ],
      compression_upstream_accept_encoding: 'prefer_identity',
    })
    expect(patchGlobalCompression({}, form)).toEqual({
      compression: {
        enabled: true,
        algorithms: ['zstd', 'br'],
        levels: { br: 6 },
        min_size: 2048,
        max_size: 4096,
        static_extensions: ['.css', '.js'],
        mime_types: ['text/plain'],
        exclude_paths: ['/api/', { match: '^/dl/.*$', match_type: 'regexp' }],
        upstream_accept_encoding: 'prefer_identity',
      },
    })
  })

  it('writes static_extensions: [] for the explicit "disable suffix gate" mode', () => {
    const form = globalOn({ compression_static_extensions: [], compression_static_extensions_empty: true })
    expect(patchGlobalCompression({}, form)).toEqual({
      compression: { enabled: true, static_extensions: [] },
    })
  })

  it('keeps hand-tuned fields when compression is turned off', () => {
    const form = globalOn({
      compression_enabled: 'off',
      compression_algorithms: ['gzip'],
    })
    expect(patchGlobalCompression({}, form)).toEqual({
      compression: { algorithms: ['gzip'], enabled: false },
    })
  })

  it('round-trips through the module doc', () => {
    const first = patchGlobalCompression(
      {},
      globalOn({
        compression_levels: { br: 6, zstd: 9 },
        compression_static_extensions: ['.css'],
        compression_exclude_paths: [{ match: '/api/', match_type: 'auto' }],
      }),
    )
    const second = patchGlobalCompression(first, compressionFromDoc(first))
    expect(second).toEqual(first)
  })
})

describe('rule / path layer mapping', () => {
  it('starts unchecked with an empty algorithms list (inherit everything)', () => {
    const form = ruleToForm({})
    expect(form.compression_override).toBe(false)
    expect(form.compression_algorithms).toEqual([])
    expect(buildCompressionLayer(form)).toBeUndefined()
  })

  it('reads scalar and explicit exclude paths plus empty lists', () => {
    const form = compressionLayerFromDoc({
      enabled: false,
      algorithms: ['gzip'],
      levels: { gzip: 7 },
      min_size: 512,
      max_size: 0,
      static_extensions: [],
      mime_types: [],
      exclude_paths: ['/static/*', { match: '^/dl/.*$', match_type: 'regex' }],
      upstream_accept_encoding: 'prefer_identity',
    })
    expect(form.compression_override).toBe(true)
    expect(form.compression_enabled).toBe('off')
    expect(form.compression_algorithms).toEqual(['gzip'])
    expect(form.compression_levels).toEqual({ gzip: 7 })
    expect(form.compression_min_size).toBe(512)
    expect(form.compression_max_size).toBe(0)
    expect(form.compression_static_extensions_empty).toBe(true)
    expect(form.compression_mime_types_empty).toBe(true)
    expect(form.compression_exclude_paths).toEqual([
      { match: '/static/*', match_type: 'auto' },
      { match: '^/dl/.*$', match_type: 'regexp' },
    ])
    expect(form.compression_upstream_accept_encoding).toBe('prefer_identity')
  })

  it('writes a local block for rule edits and drops it when unchecked', () => {
    const form = layerOn({
      compression_enabled: 'off',
      compression_levels: { br: 0 },
      compression_min_size: 0,
      compression_max_size: 0,
      compression_static_extensions_empty: true,
      compression_mime_types_empty: true,
      compression_exclude_paths: [{ match: '/api/', match_type: 'auto' }],
      compression_upstream_accept_encoding: 'prefer_identity',
    })
    const rule = formToRule({ ...emptyRuleForm(), host: 'a.example.com', ...form })
    expect(rule.compression).toEqual({
      enabled: false,
      levels: { br: 0 },
      min_size: 0,
      max_size: 0,
      static_extensions: [],
      mime_types: [],
      exclude_paths: ['/api/'],
      upstream_accept_encoding: 'prefer_identity',
    })

    const inheritRule = formToRule(
      { ...emptyRuleForm(), host: 'a.example.com', compression_override: false },
      { compression: { enabled: true } },
    )
    expect(inheritRule.compression).toBeUndefined()
  })

  it('maps path-level compression both ways', () => {
    const pathForm = {
      ...emptyPathForm(),
      path: '/static',
      compression_override: true,
      compression_enabled: 'on' as const,
      compression_algorithms: ['br'] as ('br' | 'zstd' | 'gzip' | 'deflate')[],
    }
    const row = formToPath(pathForm)
    expect(row.compression).toEqual({ enabled: true, algorithms: ['br'] })
    expect(pathToForm({ path: '/static', backend: {}, compression: row.compression }).compression_algorithms).toEqual([
      'br',
    ])
  })

  it('renders a sidebar badge', () => {
    expect(compressionLayerBadge(emptyCompressionLayerForm())).toBeUndefined()
    expect(compressionLayerBadge(layerOn())).toBe('覆盖')
    expect(compressionLayerBadge(layerOn({ compression_enabled: 'on' }))).toBe('开')
    expect(
      compressionLayerBadge(layerOn({ compression_enabled: 'on', compression_algorithms: ['gzip'] })),
    ).toBe('开 gzip')
    expect(
      compressionLayerBadge(layerOn({ compression_enabled: 'off', compression_algorithms: ['gzip'] })),
    ).toBe('关')
  })
})

describe('auto inference', () => {
  it('mirrors the server-side inference', () => {
    expect(inferCompressionMatchType('/api')).toBe('exact')
    expect(inferCompressionMatchType('/img/')).toBe('prefix')
    expect(inferCompressionMatchType('/static/*')).toBe('prefix')
    expect(inferCompressionMatchType('^/dl/.*$')).toBe('regexp')
    expect(inferCompressionMatchType('/a?b')).toBe('regexp')
  })

  it('honours explicit match types', () => {
    expect(effectiveCompressionMatchType({ match: '/api/', match_type: 'exact' })).toBe('exact')
    expect(effectiveCompressionMatchType({ match: '/api/', match_type: 'auto' })).toBe('prefix')
    expect(effectiveCompressionMatchType({ match: '/api/', match_type: 'regexp' })).toBe('regexp')
  })
})

describe('compressionYamlSummary', () => {
  it('labels rule/path rows from the raw YAML object', () => {
    expect(compressionYamlSummary(undefined)).toBeNull()
    expect(compressionYamlSummary({})).toBeNull()
    expect(compressionYamlSummary({ enabled: false })).toBe('压缩关')
    expect(compressionYamlSummary({ enabled: true })).toBe('压缩开')
    expect(compressionYamlSummary({ enabled: true, algorithms: ['gzip', 'br'] })).toBe('压缩 gzip/br')
    expect(compressionYamlSummary({ algorithms: ['zstd'] })).toBe('压缩 zstd')
  })
})

describe('validation', () => {
  it('accepts an empty checked override (warns, does not block)', () => {
    const validation = validateCompressionForm(layerOn(), 'rule')
    expect(validation.errors).toEqual([])
    expect(validation.warnings.map((issue) => issue.code)).toContain('empty_override')
  })

  it('rejects unknown algorithms and unknown upstream modes', () => {
    const validation = validateCompressionForm(
      layerOn({
        compression_algorithms: ['gzip', 'brotli' as never],
        compression_upstream_accept_encoding: 'gzip' as CompressionUpstreamMode,
      }),
      'path',
    )
    expect(validation.errors.map((issue) => issue.code)).toEqual(
      expect.arrayContaining(['unknown_algorithm', 'invalid_upstream_mode']),
    )
  })

  it('requires at least one algorithm when the global layer is enabled', () => {
    const validation = validateCompressionForm(
      globalOn({ compression_algorithms: [] }),
      'global',
    )
    expect(validation.errors.map((issue) => issue.code)).toContain('empty_algorithms')
  })

  it('rejects out-of-range levels per coding', () => {
    const codes = (levels: Record<string, number>) =>
      validateCompressionForm(layerOn({ compression_levels: levels }), 'rule').errors.map(
        (issue) => issue.code,
      )
    expect(codes({ gzip: 10 })).toContain('invalid_level')
    expect(codes({ br: 12 })).toContain('invalid_level')
    expect(codes({ zstd: 0 })).toContain('invalid_level')
    expect(codes({ br: 0 })).toEqual([])
    expect(codes({ zstd: 22, gzip: 9, deflate: 1 })).toEqual([])
  })

  it('validates sizes', () => {
    expect(
      validateCompressionForm(layerOn({ compression_min_size: -1 }), 'rule').errors.map(
        (issue) => issue.code,
      ),
    ).toContain('invalid_min_size')
    expect(
      validateCompressionForm(layerOn({ compression_max_size: -5 }), 'rule').errors.map(
        (issue) => issue.code,
      ),
    ).toContain('invalid_max_size')
    const maxBelowMin = validateCompressionForm(
      layerOn({ compression_min_size: 2048, compression_max_size: 1024 }),
      'rule',
    )
    expect(maxBelowMin.errors.map((issue) => issue.code)).toContain('max_below_min')
    const maxWithoutMin = validateCompressionForm(
      layerOn({ compression_max_size: 512 }),
      'rule',
    )
    expect(maxWithoutMin.errors).toEqual([])
    expect(maxWithoutMin.warnings.map((issue) => issue.code)).toContain('max_below_default_min')
  })

  it('validates extensions and mime types', () => {
    const validation = validateCompressionForm(
      layerOn({
        compression_static_extensions: ['css', '.js'],
        compression_mime_types: ['text', 'text/html', 'image/png'],
      }),
      'rule',
    )
    expect(validation.errors.map((issue) => issue.code)).toContain('invalid_extension')
    expect(validation.errors.map((issue) => issue.code)).toContain('invalid_mime_type')
  })

  it('validates exclude paths (empty, regexp, canonical prefix, duplicates)', () => {
    const validation = validateCompressionForm(
      layerOn({
        compression_exclude_paths: [
          { match: '', match_type: 'auto' },
          { match: '[a', match_type: 'regexp' },
          { match: 'api/x', match_type: 'auto' },
          { match: '/api/', match_type: 'prefix' },
          { match: '/api/', match_type: 'prefix' },
        ],
      }),
      'rule',
    )
    const codes = validation.errors.map((issue) => issue.code)
    expect(codes).toContain('empty_exclude_match')
    expect(codes).toContain('invalid_regexp')
    expect(codes).toContain('invalid_exclude_path')
    expect(validation.warnings.map((issue) => issue.code)).toContain('duplicate_exclude')
    expect(validation.errors.map((issue) => issue.index)).toEqual(
      expect.arrayContaining([0, 1, 2]),
    )
  })
})

describe('route list / detail labels', () => {
  it('appends the compression suffix to ruleSummary and pathSummary', () => {
    expect(ruleSummary({ backend: { service: { name: 'app', port: 80 } } })).not.toContain('压缩')
    expect(
      ruleSummary({
        backend: { service: { name: 'app', port: 80 } },
        compression: { enabled: true, algorithms: ['gzip', 'br'] },
      }),
    ).toContain('压缩 gzip/br')
    expect(
      ruleSummary({
        backend: { service: { name: 'app', port: 80 } },
        compression: { enabled: false },
      }),
    ).toContain('压缩关')
    expect(
      pathSummary({ backend: { service: { name: 'app', port: 80 } }, compression: { enabled: false } }),
    ).toContain('压缩关')
  })
})

describe('save guards', () => {
  it('blocks rule/path save on compression errors', () => {
    const rule = { ...emptyRuleForm(), host: 'a.example.com', compression_override: true, compression_levels: { gzip: 99 } }
    expect(ruleSaveDisabled(rule)).toBe(true)

    const fixed = { ...rule, compression_levels: { gzip: 9 } }
    expect(ruleSaveDisabled(fixed)).toBe(false)

    const path = { ...emptyPathForm(), compression_override: true, compression_static_extensions: ['css'] }
    expect(pathSaveDisabled(path)).toBe(true)
    expect(pathSaveDisabled({ ...emptyPathForm(), compression_static_extensions: ['.css'] })).toBe(false)
  })
})

describe('buildCompressionYAML preview', () => {
  it('renders a rule layer snippet with nested levels and lists', () => {
    const yaml = buildCompressionYAML(
      layerOn({
        compression_enabled: 'on',
        compression_algorithms: ['br', 'gzip'],
        compression_levels: { br: 6 },
        compression_static_extensions: ['.css', '.js'],
        compression_exclude_paths: [{ match: '/api/', match_type: 'auto' }],
      }),
      'rule',
    )
    expect(yaml).toContain('compression:')
    expect(yaml).toContain('enabled: true')
    expect(yaml).toContain('levels:')
    expect(yaml).toContain('br: 6')
    expect(yaml).toContain('- .css')
    expect(yaml).toContain('- /api/')
  })

  it('explains inheritance when the layer override is off', () => {
    expect(buildCompressionYAML(emptyCompressionLayerForm(), 'path')).toContain('# 不写入 compression')
    expect(buildCompressionYAML(compressionFromDoc({}), 'global')).toContain('# 未配置 compression')
  })
})
