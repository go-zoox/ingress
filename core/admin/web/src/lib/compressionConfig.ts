/**
 * Static-asset compression (`compression`) form helpers.
 *
 * Config shape is frozen (three layers: global -> `rules[].compression` ->
 * `rules[].paths[].compression`):
 *
 * ```yaml
 * compression:
 *   enabled: true                 # *bool; omitted = inherit, local false = off
 *   algorithms: [br, zstd, gzip]  # string[]; local replaces inherited list
 *   levels: {br: 4, zstd: 3}      # per-coding merge; 0 = encoder default
 *   min_size: 1024                # >= 0
 *   max_size: 0                   # 0 = unlimited; non-zero must be >= min_size
 *   static_extensions: [.html]    # local replaces; [] disables the suffix gate
 *   mime_types: [text/html]       # local replaces; [] resets to built-in allowlist
 *   exclude_paths:                # scalar == auto; local appends to inherited list
 *     - /api/
 *     - match: ^/download/.*$
 *       match_type: regexp
 *   upstream_accept_encoding: passthrough # or prefer_identity
 * ```
 *
 * The admin console edits the global block through the `compression` config
 * module doc and rule/path blocks through the rule editor sidebar. The module
 * doc holds only the global layer, so UI-side defaults are shown but never
 * written back verbatim (except for values that must be explicit to express
 * intent, e.g. disabling the suffix gate with `static_extensions: []`).
 */
import { inferMatchType, isCanonicalPath, prefixOf, yamlScalar } from './authExcludePaths'

export type CompressionAlgorithm = 'br' | 'zstd' | 'gzip' | 'deflate'

export const COMPRESSION_ALGORITHMS: readonly CompressionAlgorithm[] = [
  'br',
  'zstd',
  'gzip',
  'deflate',
] as const

export const COMPRESSION_ALGORITHM_LABELS: Record<CompressionAlgorithm, string> = {
  br: 'br（Brotli）',
  zstd: 'zstd（Zstandard）',
  gzip: 'gzip',
  deflate: 'deflate（zlib）',
}

export type CompressionExcludeMatchType = 'auto' | 'exact' | 'prefix' | 'regexp'
export type CompressionResolvedMatchType = Exclude<CompressionExcludeMatchType, 'auto'>

export const COMPRESSION_EXCLUDE_MATCH_TYPES: readonly CompressionExcludeMatchType[] = [
  'auto',
  'exact',
  'prefix',
  'regexp',
] as const

export const COMPRESSION_EXCLUDE_TYPE_LABELS: Record<CompressionMatchTypeLabelKey, string> = {
  auto: 'auto（自动推断）',
  exact: 'exact（精确匹配）',
  prefix: 'prefix（前缀匹配）',
  regexp: 'regexp（正则匹配）',
}

type CompressionMatchTypeLabelKey = CompressionExcludeMatchType

export interface CompressionLevelRange {
  min: number
  max: number
}

/** Encoder level ranges accepted by the server (0 always means "encoder default"). */
export const COMPRESSION_LEVEL_RANGES: Record<CompressionAlgorithm, CompressionLevelRange> = {
  br: { min: 0, max: 11 },
  zstd: { min: 1, max: 22 },
  gzip: { min: 1, max: 9 },
  deflate: { min: 1, max: 9 },
}

/** Built-in server defaults, mirrored for display and diffing. */
export const DEFAULT_COMPRESSION_ALGORITHMS: CompressionAlgorithm[] = ['br', 'zstd', 'gzip', 'deflate']
export const DEFAULT_COMPRESSION_LEVELS: Record<CompressionAlgorithm, number> = {
  br: 4,
  zstd: 3,
  gzip: 5,
  deflate: 5,
}
export const DEFAULT_COMPRESSION_MIN_SIZE = 1024
export const DEFAULT_COMPRESSION_MAX_SIZE = 0
export const DEFAULT_COMPRESSION_STATIC_EXTENSIONS: string[] = [
  '.html',
  '.htm',
  '.css',
  '.js',
  '.mjs',
  '.json',
  '.svg',
  '.map',
  '.txt',
  '.xml',
  '.wasm',
  '.webmanifest',
]
export const DEFAULT_COMPRESSION_UPSTREAM_ACCEPT_ENCODING = 'passthrough' as const

export type CompressionUpstreamMode = '' | 'passthrough' | 'prefer_identity'

export const COMPRESSION_UPSTREAM_MODES: readonly CompressionUpstreamMode[] = [
  'passthrough',
  'prefer_identity',
] as const

export const COMPRESSION_UPSTREAM_MODE_LABELS: Record<CompressionUpstreamMode, string> = {
  '': '继承上层 / 默认（passthrough）',
  passthrough: 'passthrough（透传客户端 Accept-Encoding）',
  prefer_identity: 'prefer_identity（请求上游用 identity，由 ingress 压缩）',
}

export type CompressionEnabledMode = 'inherit' | 'on' | 'off'

export type CompressionLevelMap = Partial<Record<CompressionAlgorithm, number>>

export interface CompressionExcludePathForm {
  match: string
  match_type: CompressionExcludeMatchType
}

/**
 * Shared form slice for all three layers. Rule/path forms additionally carry
 * `compression_override` (see {@link CompressionLayerFormSlice}): unchecked
 * means "inherit the parent layer", checked always writes an explicit
 * `compression:` block (even `{}` is intentionally skipped).
 */
export type CompressionFormSlice = {
  compression_enabled: CompressionEnabledMode
  compression_algorithms: CompressionAlgorithm[]
  compression_levels: CompressionLevelMap
  compression_min_size: number | undefined
  compression_max_size: number | undefined
  compression_static_extensions: string[]
  /** `true` writes an explicit `static_extensions: []` (disables the suffix gate). */
  compression_static_extensions_empty: boolean
  compression_mime_types: string[]
  /** `true` writes an explicit `mime_types: []` (clears inherited custom MIME types). */
  compression_mime_types_empty: boolean
  compression_exclude_paths: CompressionExcludePathForm[]
  compression_upstream_accept_encoding: CompressionUpstreamMode
}

export type CompressionLayerFormSlice = CompressionFormSlice & {
  compression_override: boolean
}

export function emptyCompressionForm(): CompressionFormSlice {
  return {
    compression_enabled: 'inherit',
    compression_algorithms: [...DEFAULT_COMPRESSION_ALGORITHMS],
    compression_levels: {},
    compression_min_size: undefined,
    compression_max_size: undefined,
    compression_static_extensions: [],
    compression_static_extensions_empty: false,
    compression_mime_types: [],
    compression_mime_types_empty: false,
    compression_exclude_paths: [],
    compression_upstream_accept_encoding: '',
  }
}

export function emptyCompressionLayerForm(): CompressionLayerFormSlice {
  // A local layer starts empty: every field inherits the parent layer, so the
  // algorithms list must stay empty (an empty list means "inherit", not "use
  // the built-in default list" — the latter only applies to the global layer).
  return {
    compression_override: false,
    ...emptyCompressionForm(),
    compression_algorithms: [],
  }
}

// ---------------------------------------------------------------------------
// low-level readers
// ---------------------------------------------------------------------------

function asRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

export function numberOrUndefined(value: unknown): number | undefined {
  if (typeof value === 'number') return Number.isFinite(value) ? value : undefined
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value.trim())
    return Number.isFinite(parsed) ? parsed : undefined
  }
  return undefined
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  return value
    .map((item) => (typeof item === 'string' ? item : typeof item === 'number' ? String(item) : ''))
    .filter((item) => item !== '')
}

function normalizeExcludeMatchType(value: unknown): CompressionExcludeMatchType {
  const raw = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (raw === 'regex') return 'regexp' // legacy/server spelling
  if (raw === 'exact' || raw === 'prefix' || raw === 'regexp' || raw === 'auto') return raw
  return 'auto'
}

export function compressionExcludePathsFromYAML(value: unknown): CompressionExcludePathForm[] {
  if (!Array.isArray(value)) return []
  const entries: CompressionExcludePathForm[] = []
  for (const item of value) {
    if (typeof item === 'string') {
      const match = item.trim()
      if (match !== '') entries.push({ match, match_type: 'auto' })
      continue
    }
    const entry = asRecord(item)
    const match = typeof entry.match === 'string' ? entry.match.trim() : ''
    if (match === '') continue
    entries.push({ match, match_type: normalizeExcludeMatchType(entry.match_type) })
  }
  return entries
}

function levelsFromYAML(value: unknown): CompressionLevelMap {
  const raw = asRecord(value)
  const levels: CompressionLevelMap = {}
  for (const algorithm of COMPRESSION_ALGORITHMS) {
    const level = numberOrUndefined(raw[algorithm])
    if (level !== undefined) levels[algorithm] = level
  }
  return levels
}

function enabledModeFromYAML(value: unknown): CompressionEnabledMode {
  if (value === true) return 'on'
  if (value === false) return 'off'
  return 'inherit'
}

function upstreamModeFromYAML(value: unknown): CompressionUpstreamMode {
  const raw = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (raw === 'passthrough' || raw === 'prefer_identity') return raw as CompressionUpstreamMode
  return raw === '' ? '' : (raw as CompressionUpstreamMode)
}

/** Unknown algorithm spellings are preserved so validation can report them. */
function algorithmsFromYAML(value: unknown): CompressionAlgorithm[] {
  return stringList(value).map((item) => item.trim().toLowerCase()) as CompressionAlgorithm[]
}

// ---------------------------------------------------------------------------
// global layer (config module doc)
// ---------------------------------------------------------------------------

/**
 * Read the global `compression` block from the config module doc. UI-only
 * defaults are materialized (algorithms / levels / min_size / static
 * extensions) so the form shows the effective configuration; the writer diffs
 * them back out so the YAML never grows defaults nobody asked for.
 */
export function compressionFromDoc(doc: unknown): CompressionFormSlice {
  const block = asRecord(asRecord(doc).compression)
  const rawAlgorithms = algorithmsFromYAML(block.algorithms)
  const staticExtensions = block.static_extensions
  const hasStaticExtensions = Array.isArray(staticExtensions)
  const extensions = stringList(staticExtensions)
  return {
    compression_enabled: block.enabled === true ? 'on' : 'off',
    compression_algorithms:
      rawAlgorithms.length === 0
        ? [...DEFAULT_COMPRESSION_ALGORITHMS]
        : rawAlgorithms,
    compression_levels: {
      ...DEFAULT_COMPRESSION_LEVELS,
      ...levelsFromYAML(block.levels),
    },
    compression_min_size: numberOrUndefined(block.min_size) ?? DEFAULT_COMPRESSION_MIN_SIZE,
    compression_max_size: numberOrUndefined(block.max_size) ?? DEFAULT_COMPRESSION_MAX_SIZE,
    compression_static_extensions:
      hasStaticExtensions && extensions.length === 0
        ? []
        : extensions.length > 0
          ? extensions
          : [...DEFAULT_COMPRESSION_STATIC_EXTENSIONS],
    compression_static_extensions_empty: hasStaticExtensions && extensions.length === 0,
    compression_mime_types: stringList(block.mime_types),
    compression_mime_types_empty: false,
    compression_exclude_paths: compressionExcludePathsFromYAML(block.exclude_paths),
    compression_upstream_accept_encoding:
      upstreamModeFromYAML(block.upstream_accept_encoding) || DEFAULT_COMPRESSION_UPSTREAM_ACCEPT_ENCODING,
  }
}

// ---------------------------------------------------------------------------
// rule / path layers
// ---------------------------------------------------------------------------

export function compressionLayerFromDoc(value: unknown): CompressionLayerFormSlice {
  const block = asRecord(value)
  if (Object.keys(block).length === 0) return emptyCompressionLayerForm()
  const staticExtensions = block.static_extensions
  const hasStaticExtensions = Array.isArray(staticExtensions)
  return {
    compression_override: true,
    compression_enabled: enabledModeFromYAML(block.enabled),
    compression_algorithms: algorithmsFromYAML(block.algorithms),
    compression_levels: levelsFromYAML(block.levels),
    compression_min_size: numberOrUndefined(block.min_size),
    compression_max_size: numberOrUndefined(block.max_size),
    compression_static_extensions: stringList(staticExtensions),
    compression_static_extensions_empty: hasStaticExtensions && stringList(staticExtensions).length === 0,
    compression_mime_types: stringList(block.mime_types),
    compression_mime_types_empty: block.mime_types !== undefined && Array.isArray(block.mime_types) && stringList(block.mime_types).length === 0,
    compression_exclude_paths: compressionExcludePathsFromYAML(block.exclude_paths),
    compression_upstream_accept_encoding: upstreamModeFromYAML(block.upstream_accept_encoding),
  }
}

// ---------------------------------------------------------------------------
// writers
// ---------------------------------------------------------------------------

/** Valid algorithm ids only; unknown values are dropped (validation blocks save). */
export function validCompressionAlgorithms(list: unknown): CompressionAlgorithm[] {
  if (!Array.isArray(list)) return []
  const seen = new Set<string>()
  const out: CompressionAlgorithm[] = []
  for (const item of list) {
    if (typeof item !== 'string') continue
    const id = item.trim().toLowerCase() as CompressionAlgorithm
    if (!COMPRESSION_ALGORITHMS.includes(id) || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

function trimList(list: unknown): string[] {
  if (!Array.isArray(list)) return []
  return list
    .map((item) => (typeof item === 'string' ? item.trim() : ''))
    .filter((item) => item !== '')
}

function sameStringList(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((item, index) => item === b[index])
}

function levelBlock(levels: CompressionLevelMap): Record<string, number> {
  const out: Record<string, number> = {}
  for (const algorithm of COMPRESSION_ALGORITHMS) {
    const level = numberOrUndefined(levels[algorithm])
    if (level !== undefined) out[algorithm] = level
  }
  return out
}

/**
 * Serialize ordered exclude paths. `auto` entries keep the scalar shorthand
 * (server normalizes them); explicit match types use the mapping form.
 */
export function buildCompressionExcludePathsYAML(
  entries: CompressionExcludePathForm[],
): Array<string | Record<string, string>> {
  const out: Array<string | Record<string, string>> = []
  for (const entry of entries) {
    const match = (entry?.match ?? '').trim()
    if (match === '') continue
    const matchType = entry.match_type ?? 'auto'
    if (matchType === 'auto') {
      out.push(match)
    } else if (COMPRESSION_EXCLUDE_MATCH_TYPES.includes(matchType)) {
      out.push({ match, match_type: matchType })
    } else {
      out.push(match)
    }
  }
  return out
}

/**
 * Build the global `compression:` block (or `undefined` when the module doc
 * should not carry a compression block at all). Only non-default values are
 * written; `enabled: false` is written when other fields are preserved so that
 * turning compression off never silently discards hand-tuned settings.
 */
export function buildGlobalCompressionBlock(
  form: CompressionFormSlice,
): Record<string, unknown> | undefined {
  const enabled = form.compression_enabled === 'on'
  const block: Record<string, unknown> = {}

  const algorithms = validCompressionAlgorithms(form.compression_algorithms)
  if (algorithms.length > 0 && !sameStringList(algorithms, DEFAULT_COMPRESSION_ALGORITHMS)) {
    block.algorithms = algorithms
  }

  const levels = levelBlock(form.compression_levels)
  const levelDiff: Record<string, number> = {}
  for (const [algorithm, level] of Object.entries(levels)) {
    if (level !== DEFAULT_COMPRESSION_LEVELS[algorithm as CompressionAlgorithm]) {
      levelDiff[algorithm] = level
    }
  }
  if (Object.keys(levelDiff).length > 0) block.levels = levelDiff

  const minSize = numberOrUndefined(form.compression_min_size)
  if (minSize !== undefined && minSize !== DEFAULT_COMPRESSION_MIN_SIZE) block.min_size = minSize

  const maxSize = numberOrUndefined(form.compression_max_size)
  if (maxSize !== undefined && maxSize !== DEFAULT_COMPRESSION_MAX_SIZE) block.max_size = maxSize

  const extensions = trimList(form.compression_static_extensions)
  if (form.compression_static_extensions_empty) {
    block.static_extensions = []
  } else if (extensions.length > 0 && !sameStringList(extensions, DEFAULT_COMPRESSION_STATIC_EXTENSIONS)) {
    block.static_extensions = extensions
  }

  const mimeTypes = trimList(form.compression_mime_types)
  if (mimeTypes.length > 0) block.mime_types = mimeTypes

  const excludePaths = buildCompressionExcludePathsYAML(form.compression_exclude_paths)
  if (excludePaths.length > 0) block.exclude_paths = excludePaths

  if (form.compression_upstream_accept_encoding === 'prefer_identity') {
    block.upstream_accept_encoding = 'prefer_identity'
  }

  if (enabled) {
    block.enabled = true
    return block
  }
  if (Object.keys(block).length === 0) return undefined
  block.enabled = false
  return block
}

/**
 * Apply the global form to the config module doc. Returns a new doc object;
 * the `compression` block is dropped when it would be empty.
 */
export function patchGlobalCompression(
  doc: unknown,
  form: CompressionFormSlice,
): Record<string, unknown> {
  const next = { ...asRecord(doc) }
  const block = buildGlobalCompressionBlock(form)
  if (block === undefined) {
    delete next.compression
  } else {
    next.compression = block
  }
  return next
}

/**
 * Build a rule/path local `compression:` block. Returns `undefined` when the
 * override checkbox is off (inherit) or when nothing is set on a checked
 * override (the form shows a warning in that case).
 *
 * Note: `min_size` / `max_size` are written whenever the field has a value so a
 * local `0` can deliberately override an inherited non-zero `max_size`.
 */
export function buildCompressionLayer(
  form: CompressionLayerFormSlice,
): Record<string, unknown> | undefined {
  if (!form.compression_override) return undefined
  const block: Record<string, unknown> = {}

  if (form.compression_enabled === 'on') block.enabled = true
  else if (form.compression_enabled === 'off') block.enabled = false

  const algorithms = validCompressionAlgorithms(form.compression_algorithms)
  if (algorithms.length > 0) block.algorithms = algorithms

  const levels = levelBlock(form.compression_levels)
  if (Object.keys(levels).length > 0) block.levels = levels

  const minSize = numberOrUndefined(form.compression_min_size)
  if (minSize !== undefined) block.min_size = minSize

  const maxSize = numberOrUndefined(form.compression_max_size)
  if (maxSize !== undefined) block.max_size = maxSize

  const extensions = trimList(form.compression_static_extensions)
  if (form.compression_static_extensions_empty) {
    block.static_extensions = []
  } else if (extensions.length > 0) {
    block.static_extensions = extensions
  }

  const mimeTypes = trimList(form.compression_mime_types)
  if (form.compression_mime_types_empty) {
    block.mime_types = []
  } else if (mimeTypes.length > 0) {
    block.mime_types = mimeTypes
  }

  const excludePaths = buildCompressionExcludePathsYAML(form.compression_exclude_paths)
  if (excludePaths.length > 0) block.exclude_paths = excludePaths

  if (form.compression_upstream_accept_encoding) {
    block.upstream_accept_encoding = form.compression_upstream_accept_encoding
  }

  return Object.keys(block).length > 0 ? block : undefined
}

// ---------------------------------------------------------------------------
// inference / labels
// ---------------------------------------------------------------------------

/** Mirror of the server-side `auto` inference for compression exclude paths. */
export function inferCompressionMatchType(match: string): CompressionResolvedMatchType {
  const inferred = inferMatchType(match)
  return inferred === 'regex' ? 'regexp' : inferred
}

export function effectiveCompressionMatchType(
  entry: CompressionExcludePathForm,
): CompressionResolvedMatchType {
  const explicit = entry?.match_type ?? 'auto'
  if (explicit !== 'auto' && COMPRESSION_EXCLUDE_MATCH_TYPES.includes(explicit)) {
    return explicit as CompressionResolvedMatchType
  }
  return inferCompressionMatchType(entry?.match ?? '')
}

export function compressionMatchTypeLabel(entry: CompressionExcludePathForm): string {
  const resolved = effectiveCompressionMatchType(entry)
  return COMPRESSION_EXCLUDE_TYPE_LABELS[resolved]
}

export function compressionAutoInferenceLabel(entry: CompressionExcludePathForm): string {
  return `auto → ${compressionMatchTypeLabel({ ...entry, match_type: 'auto' })}`
}

/**
 * Row/detail suffix for a compression block (`· 压缩 br/zstd`). Reads the raw
 * YAML object, so route list rows and path rows can render it without any
 * backend support. Returns `null` when no compression block is configured.
 */
export function compressionYamlSummary(block: unknown): string | null {
  const raw = asRecord(block)
  if (Object.keys(raw).length === 0) return null
  if (raw.enabled === false) return '压缩关'
  const algorithms = validCompressionAlgorithms(raw.algorithms)
  const label = algorithms.length === 0 ? '压缩开' : `压缩 ${algorithms.join('/')}`
  return label
}

/** Sidebar badge for rule/path editor sections. */
export function compressionLayerBadge(form: CompressionLayerFormSlice): string | undefined {
  if (!form?.compression_override) return undefined
  if (form.compression_enabled === 'off') return '关'
  const algorithms = validCompressionAlgorithms(form.compression_algorithms)
  if (form.compression_enabled === 'on') {
    return algorithms.length === 0 ? '开' : `开 ${algorithms.join('/')}`
  }
  return algorithms.length === 0 ? '覆盖' : algorithms.join('/')
}

// ---------------------------------------------------------------------------
// YAML preview
// ---------------------------------------------------------------------------

function yamlValue(value: unknown): string {
  if (typeof value === 'boolean' || typeof value === 'number') return String(value)
  if (typeof value === 'string') return yamlScalar(value)
  return yamlScalar(String(value))
}

function emitYAMLBlock(block: Record<string, unknown>, indent = 0): string[] {
  const pad = ' '.repeat(indent)
  const lines: string[] = []
  for (const [key, value] of Object.entries(block)) {
    if (value === undefined) continue
    if (Array.isArray(value)) {
      if (value.length === 0) {
        lines.push(`${pad}${key}: []`)
        continue
      }
      lines.push(`${pad}${key}:`)
      for (const item of value) {
        if (item !== null && typeof item === 'object' && !Array.isArray(item)) {
          const entries = Object.entries(item as Record<string, unknown>)
          if (entries.length === 0) {
            lines.push(`${pad}  - {}`)
            continue
          }
          const [firstKey, firstValue] = entries[0]
          lines.push(`${pad}  - ${firstKey}: ${yamlValue(firstValue)}`)
          for (const [extraKey, extraValue] of entries.slice(1)) {
            lines.push(`${pad}    ${extraKey}: ${yamlValue(extraValue)}`)
          }
        } else {
          lines.push(`${pad}  - ${yamlValue(item)}`)
        }
      }
      continue
    }
    if (value !== null && typeof value === 'object') {
      const nested = emitYAMLBlock(value as Record<string, unknown>, indent + 2)
      if (nested.length === 0) {
        lines.push(`${pad}${key}: {}`)
      } else {
        lines.push(`${pad}${key}:`)
        lines.push(...nested)
      }
      continue
    }
    lines.push(`${pad}${key}: ${yamlValue(value)}`)
  }
  return lines
}

/**
 * Preview snippet of what the layer would write. Local layers include the
 * inherited-merge notes in the hint text, not in the YAML.
 */
export function buildCompressionYAML(
  form: CompressionFormSlice | CompressionLayerFormSlice,
  layer: 'global' | 'rule' | 'path',
): string {
  const block =
    layer === 'global'
      ? buildGlobalCompressionBlock(form)
      : buildCompressionLayer(form as CompressionLayerFormSlice)
  if (block === undefined) {
    return layer === 'global'
      ? '# 未配置 compression（全局默认关闭）'
      : '# 不写入 compression（继承上层）'
  }
  return emitYAMLBlock({ compression: block }).join('\n')
}

// ---------------------------------------------------------------------------
// validation
// ---------------------------------------------------------------------------

export type CompressionIssueCode =
  | 'unknown_algorithm'
  | 'duplicate_algorithm'
  | 'empty_algorithms'
  | 'invalid_level'
  | 'invalid_min_size'
  | 'invalid_max_size'
  | 'max_below_min'
  | 'max_below_default_min'
  | 'invalid_extension'
  | 'duplicate_extension'
  | 'invalid_mime_type'
  | 'duplicate_mime_type'
  | 'empty_exclude_match'
  | 'invalid_match_type'
  | 'invalid_regexp'
  | 'invalid_exclude_path'
  | 'duplicate_exclude'
  | 'invalid_upstream_mode'
  | 'empty_override'

export type CompressionIssueField =
  | 'enabled'
  | 'algorithms'
  | 'levels'
  | 'min_size'
  | 'max_size'
  | 'static_extensions'
  | 'mime_types'
  | 'exclude_paths'
  | 'upstream_accept_encoding'

export interface CompressionIssue {
  level: 'error' | 'warn'
  code: CompressionIssueCode
  message: string
  field?: CompressionIssueField
  /** exclude_paths entry index, when the issue belongs to one row. */
  index?: number
}

export interface CompressionValidation {
  issues: CompressionIssue[]
  errors: CompressionIssue[]
  warnings: CompressionIssue[]
}

export type CompressionValidateLayer = 'global' | 'rule' | 'path'

/**
 * Client-side mirror of `core/compression` compile-time validation. Error-level
 * issues block saving the rule / applying the global module.
 */
export function validateCompressionForm(
  form: CompressionFormSlice,
  layer: CompressionValidateLayer,
): CompressionValidation {
  const issues: CompressionIssue[] = []
  const add = (
    level: 'error' | 'warn',
    code: CompressionIssueCode,
    message: string,
    extra: { field?: CompressionIssueField; index?: number } = {},
  ) => {
    issues.push({ level, code, message, ...extra })
  }

  // algorithms --------------------------------------------------------------
  const algorithms = Array.isArray(form.compression_algorithms) ? form.compression_algorithms : []
  const seenAlgorithms = new Set<string>()
  for (const algorithm of algorithms) {
    const id = String(algorithm)
    if (!COMPRESSION_ALGORITHMS.includes(id as CompressionAlgorithm)) {
      add(
        'error',
        'unknown_algorithm',
        `未知压缩算法 "${id}"（仅支持 br / zstd / gzip / deflate）`,
        { field: 'algorithms' },
      )
    } else if (seenAlgorithms.has(id)) {
      add('error', 'duplicate_algorithm', `压缩算法 "${id}" 重复`, { field: 'algorithms' })
    }
    seenAlgorithms.add(id)
  }
  if (layer === 'global' && form.compression_enabled === 'on' && algorithms.length === 0) {
    add(
      'error',
      'empty_algorithms',
      '全局启用压缩时至少选择一个算法（留空会回退内置默认值，请显式选择）',
      { field: 'algorithms' },
    )
  }

  // levels ------------------------------------------------------------------
  const levels = form.compression_levels ?? {}
  for (const algorithm of COMPRESSION_ALGORITHMS) {
    const value = levels[algorithm]
    if (value === undefined || value === null) continue
    const level = Number(value)
    const range = COMPRESSION_LEVEL_RANGES[algorithm]
    if (!Number.isInteger(level)) {
      add('error', 'invalid_level', `levels.${algorithm} 必须是整数`, { field: 'levels' })
      continue
    }
    if (level < range.min || level > range.max) {
      add(
        'error',
        'invalid_level',
        `levels.${algorithm} 必须在 ${range.min}-${range.max} 之间${algorithm === 'br' ? '（0 = 编码器默认）' : ''}`,
        { field: 'levels' },
      )
    }
  }

  // sizes -------------------------------------------------------------------
  const minSize = numberOrUndefined(form.compression_min_size)
  if (form.compression_min_size !== undefined && form.compression_min_size !== null) {
    if (minSize === undefined) {
      add('error', 'invalid_min_size', 'min_size 必须是 >= 0 的整数', { field: 'min_size' })
    } else if (!Number.isInteger(minSize) || minSize < 0) {
      add('error', 'invalid_min_size', 'min_size 必须是 >= 0 的整数', { field: 'min_size' })
    }
  }
  const maxSize = numberOrUndefined(form.compression_max_size)
  if (form.compression_max_size !== undefined && form.compression_max_size !== null) {
    if (maxSize === undefined) {
      add('error', 'invalid_max_size', 'max_size 必须是 >= 0 的整数（0 = 不限制）', { field: 'max_size' })
    } else if (!Number.isInteger(maxSize) || maxSize < 0) {
      add('error', 'invalid_max_size', 'max_size 必须是 >= 0 的整数（0 = 不限制）', { field: 'max_size' })
    } else if (maxSize > 0) {
      if (minSize !== undefined && maxSize < minSize) {
        add('error', 'max_below_min', `max_size（${maxSize}）不能小于 min_size（${minSize}）`, {
          field: 'max_size',
        })
      } else if (minSize === undefined && maxSize < DEFAULT_COMPRESSION_MIN_SIZE) {
        add(
          'warn',
          'max_below_default_min',
          `本层未设置 min_size；若上层继承值（默认 ${DEFAULT_COMPRESSION_MIN_SIZE}）大于 max_size，保存后配置校验会失败，建议同时设置 min_size`,
          { field: 'max_size' },
        )
      }
    }
  }

  // static extensions -------------------------------------------------------
  const extensions = Array.isArray(form.compression_static_extensions)
    ? form.compression_static_extensions
    : []
  const seenExtensions = new Set<string>()
  for (const raw of extensions) {
    const extension = String(raw ?? '').trim()
    if (extension === '') continue
    if (!extension.startsWith('.')) {
      add(
        'error',
        'invalid_extension',
        `static_extensions "${extension}" 必须以 . 开头（如 .css）`,
        { field: 'static_extensions' },
      )
    } else if (seenExtensions.has(extension)) {
      add('warn', 'duplicate_extension', `static_extensions "${extension}" 重复`, {
        field: 'static_extensions',
      })
    }
    seenExtensions.add(extension)
  }

  // mime types --------------------------------------------------------------
  const mimeTypes = Array.isArray(form.compression_mime_types) ? form.compression_mime_types : []
  const seenMimeTypes = new Set<string>()
  for (const raw of mimeTypes) {
    const mimeType = String(raw ?? '').trim()
    if (mimeType === '') continue
    if (!mimeType.includes('/') || /\s/.test(mimeType)) {
      add('error', 'invalid_mime_type', `mime_types "${mimeType}" 必须形如 text/html`, {
        field: 'mime_types',
      })
    } else if (seenMimeTypes.has(mimeType.toLowerCase())) {
      add('warn', 'duplicate_mime_type', `mime_types "${mimeType}" 重复`, { field: 'mime_types' })
    }
    seenMimeTypes.add(mimeType.toLowerCase())
  }

  // exclude paths -----------------------------------------------------------
  const excludePaths = Array.isArray(form.compression_exclude_paths)
    ? form.compression_exclude_paths
    : []
  const seenExclude = new Set<string>()
  excludePaths.forEach((entry, index) => {
    const match = (entry?.match ?? '').trim()
    if (match === '') {
      add('error', 'empty_exclude_match', '排除路径不能为空', {
        field: 'exclude_paths',
        index,
      })
      return
    }
    const matchType = entry.match_type ?? 'auto'
    if (!COMPRESSION_EXCLUDE_MATCH_TYPES.includes(matchType)) {
      add('error', 'invalid_match_type', `未知匹配方式 "${String(matchType)}"`, {
        field: 'exclude_paths',
        index,
      })
      return
    }
    const resolved = effectiveCompressionMatchType({ match, match_type: matchType })
    if (resolved === 'regexp') {
      try {
        new RegExp(match)
      } catch (error) {
        const detail = error instanceof Error ? error.message : String(error)
        add('error', 'invalid_regexp', `正则无效：${detail}`, { field: 'exclude_paths', index })
      }
    } else {
      const probe = resolved === 'prefix' ? prefixOf(match) : match
      if (!isCanonicalPath(probe)) {
        add(
          'error',
          'invalid_exclude_path',
          '排除路径必须是规范 path：以 / 开头，且不含 //、. ..、反斜杠、%2e 等',
          { field: 'exclude_paths', index },
        )
      }
    }
    const key = `${resolved}:${match}`
    if (seenExclude.has(key)) {
      add('warn', 'duplicate_exclude', `排除路径 "${match}" 重复（${resolved}）`, {
        field: 'exclude_paths',
        index,
      })
    }
    seenExclude.add(key)
  })

  // upstream negotiation ----------------------------------------------------
  const upstream = form.compression_upstream_accept_encoding
  if (upstream && upstream !== 'passthrough' && upstream !== 'prefer_identity') {
    add(
      'error',
      'invalid_upstream_mode',
      `upstream_accept_encoding "${String(upstream)}" 非法（仅 passthrough / prefer_identity）`,
      { field: 'upstream_accept_encoding' },
    )
  }

  // empty local override ----------------------------------------------------
  const layerForm = form as CompressionLayerFormSlice
  if (
    layer !== 'global' &&
    layerForm.compression_override === true &&
    buildCompressionLayer({ ...layerForm, compression_override: true }) === undefined
  ) {
    add(
      'warn',
      'empty_override',
      '已勾选覆盖但未填写任何压缩配置，保存后该层不会写入 compression（等于继承上层）',
      { field: 'enabled' },
    )
  }

  return {
    issues,
    errors: issues.filter((issue) => issue.level === 'error'),
    warnings: issues.filter((issue) => issue.level === 'warn'),
  }
}

export function hasCompressionErrors(validation: CompressionValidation): boolean {
  return validation.errors.length > 0
}

/** First error message (used by save guards to show a reason). */
export function firstCompressionError(validation: CompressionValidation): string | null {
  return validation.errors[0]?.message ?? null
}
