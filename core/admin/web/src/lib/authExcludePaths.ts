/**
 * Auth exclude paths (`backend.service.auth.exclude_paths`) helper functions.
 *
 * Pure and framework-free so the rule editor and vitest can share exactly the
 * same semantics as the Go server (`core/service/auth_exclude.go`):
 *
 * - ordered, first match wins;
 * - only the request path is matched (no query, case sensitive);
 * - non-canonical request paths fail closed (auth still applies);
 * - `match_type: auto` inference: regex metacharacters `( ) [ ] ^ $ | + ? \`
 *   -> regex; trailing `*` or `/` -> prefix (trailing `*` stripped); otherwise
 *   exact. `*` on its own is NOT a regex metacharacter.
 */

export type AuthExcludeMatchType = 'auto' | 'exact' | 'prefix' | 'regex'

/** Effective (resolved) match type after `auto` inference. */
export type AuthExcludeResolvedMatchType = Exclude<AuthExcludeMatchType, 'auto'>

/** UI/entity shape for one `exclude_paths` entry. */
export interface AuthExcludePathForm {
  match: string
  match_type: AuthExcludeMatchType
}

export const AUTH_EXCLUDE_MATCH_TYPES: readonly AuthExcludeMatchType[] = [
  'auto',
  'exact',
  'prefix',
  'regex',
]

export const AUTH_EXCLUDE_TYPE_LABELS: Record<AuthExcludeMatchType, string> = {
  auto: '自动识别',
  exact: '精确匹配',
  prefix: '前缀匹配',
  regex: '正则匹配',
}

/** The default OAuth2/OIDC callback path (`oauth2CallbackPath` on the Go side). */
export const DEFAULT_AUTH_CALLBACK_PATH = '/oauth2/callback'

/** Characters that force `match_type: auto` to regular expressions. */
const REGEX_METACHARACTERS = /[()[\]^$|+?\\]/

const PERCENT_ENCODED_UNSAFE = /%2e|%2f|%5c/i

/**
 * Mirrors the server-side canonical request path guard: reject `//`, `\`,
 * `.` / `..` segments, percent-encoded `.` `/` `\` and NUL. Matching never
 * happens on non-canonical paths (fail closed).
 */
export function isCanonicalPath(path: string): boolean {
  if (!path.startsWith('/')) return false
  if (/\/\/|\\|\u0000|[?#]/.test(path) || PERCENT_ENCODED_UNSAFE.test(path)) return false
  return !path.split('/').some((segment) => segment === '.' || segment === '..')
}

/**
 * `auto` inference for an `exclude_paths` entry.
 * Never returns `auto`; an empty string resolves to `exact` (and then fails
 * compilation with the `empty` error).
 */
export function inferMatchType(match: string): AuthExcludeResolvedMatchType {
  const raw = (match ?? '').trim()
  if (!raw) return 'exact'
  if (raw.startsWith('^') || REGEX_METACHARACTERS.test(raw)) return 'regex'
  if (raw.endsWith('*') || raw.endsWith('/')) return 'prefix'
  return 'exact'
}

/** Resolve an entry's effective match type (`auto` -> inferred). */
export function effectiveMatchType(entry: AuthExcludePathForm): AuthExcludeResolvedMatchType {
  const explicit = entry.match_type
  if (explicit && explicit !== 'auto' && AUTH_EXCLUDE_MATCH_TYPES.includes(explicit)) {
    return explicit as AuthExcludeResolvedMatchType
  }
  return inferMatchType(entry.match)
}

/** Strip the single trailing `*` used by prefix shorthand (`/static/*` -> `/static/`). */
export function prefixOf(match: string): string {
  const raw = (match ?? '').trim()
  const stripped = raw.endsWith('*') ? raw.slice(0, -1) : raw
  return stripped === '' ? '/' : stripped
}

export type AuthExcludeCompileErrorCode = 'empty' | 'invalid_regex' | 'invalid_path'

export interface AuthExcludeCompiledEntry {
  ok: true
  type: AuthExcludeResolvedMatchType
  /** The normalized match value (trimmed; for prefix the trailing `*` is stripped). */
  match: string
  exact?: string
  prefix?: string
  pattern?: RegExp
}

export interface AuthExcludeCompileFailure {
  ok: false
  type: AuthExcludeResolvedMatchType
  match: string
  code: AuthExcludeCompileErrorCode
  error: string
}

export type AuthExcludeCompileResult = AuthExcludeCompiledEntry | AuthExcludeCompileFailure

/**
 * Compile one entry into the data needed for matching, mirroring the Go
 * compiler's error semantics.
 */
export function compileEntry(entry: AuthExcludePathForm): AuthExcludeCompileResult {
  const match = (entry.match ?? '').trim()
  const type = effectiveMatchType(entry)

  if (!match) {
    return { ok: false, type, match, code: 'empty', error: '路径不能为空' }
  }

  if (type === 'regex') {
    try {
      return { ok: true, type: 'regex', match, pattern: new RegExp(match) }
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err)
      return {
        ok: false,
        type: 'regex',
        match,
        code: 'invalid_regex',
        error: `正则表达式非法：${message}`,
      }
    }
  }

  if (type === 'prefix') {
    const prefix = prefixOf(match)
    if (!isCanonicalPath(prefix)) {
      return {
        ok: false,
        type,
        match,
        code: 'invalid_path',
        error: '路径必须以 / 开头，且不能包含 //、. ..、反斜杠、? # 或 %2e / %2f / %5c',
      }
    }
    return { ok: true, type: 'prefix', match, prefix }
  }

  if (!isCanonicalPath(match)) {
    return {
      ok: false,
      type,
      match,
      code: 'invalid_path',
      error: '路径必须以 / 开头，且不能包含 //、. ..、反斜杠、? # 或 %2e / %2f / %5c',
    }
  }

  return { ok: true, type: 'exact', match, exact: match }
}

/**
 * Match one compiled entry against a request path.
 *
 * Non-canonical request paths never match (the Go server checks canonicality
 * before evaluating `exclude_paths`, so auth still applies).
 */
export function matches(compiled: AuthExcludeCompileResult, path: string): boolean {
  if (!compiled.ok) return false
  if (!isCanonicalPath(path)) return false

  switch (compiled.type) {
    case 'exact':
      return path === compiled.exact
    case 'prefix':
      return typeof compiled.prefix === 'string' && path.startsWith(compiled.prefix)
    case 'regex':
      return compiled.pattern?.test(path) === true
    default:
      return false
  }
}

export interface AuthExcludeEvaluation {
  status: 'excluded' | 'required'
  /** 0-based index of the first matching entry, `-1` when auth is required. */
  index: number
}

/** Evaluate all entries: first match wins, otherwise auth is required. */
export function evaluateEntries(entries: AuthExcludePathForm[], path: string): AuthExcludeEvaluation {
  for (let index = 0; index < entries.length; index++) {
    if (matches(compileEntry(entries[index]), path)) {
      return { status: 'excluded', index }
    }
  }
  return { status: 'required', index: -1 }
}

/**
 * Derive the callback path from a configured `redirect_url`.
 * An empty URL, or one whose path is `/`, falls back to the default callback.
 */
export function callbackPathFromURL(raw: string): string {
  const value = (raw ?? '').trim()
  if (!value) return DEFAULT_AUTH_CALLBACK_PATH
  // Go's url.Parse rejects these; the WHATWG URL parser would happily resolve them.
  if (value.startsWith('://')) return ''

  try {
    // A base is only used to parse relative redirect URLs; only the pathname is kept.
    const parsed = new URL(value, 'http://localhost')
    const path = parsed.pathname
    if (!path || path === '/') return DEFAULT_AUTH_CALLBACK_PATH
    return path.startsWith('/') ? path : `/${path}`
  } catch {
    // Go's url.Parse fails for malformed URLs too; CallbackPaths then skips them.
    return ''
  }
}

/**
 * Build the full protected callback path list: the default callback plus any
 * OAuth2 / OIDC `redirect_url` paths (both are protected regardless of the
 * currently selected auth type, matching `(*Auth).CallbackPaths` on the Go side).
 */
export function resolveCallbackPaths(
  redirectURLs: Array<string | null | undefined> = [],
): string[] {
  const out: string[] = []
  const push = (path: string) => {
    if (path && !out.includes(path)) out.push(path)
  }
  push(DEFAULT_AUTH_CALLBACK_PATH)
  for (const url of redirectURLs) {
    if (typeof url === 'string' && url.trim()) {
      push(callbackPathFromURL(url))
    }
  }
  return out
}

export type AuthExcludeIssueCode =
  | 'empty'
  | 'invalid_regex'
  | 'invalid_path'
  | 'oauth2_callback'
  | 'match_all'
  | 'duplicate'
  | 'auth_disabled'
  | 'unknown_match_type'

export interface AuthExcludeIssue {
  level: 'error' | 'warn'
  code: AuthExcludeIssueCode
  message: string
  /** 0-based entry index; absent for form-level issues (e.g. `auth_disabled`). */
  index?: number
}

export interface AuthExcludeEntryResult {
  index: number
  entry: AuthExcludePathForm
  compiled: AuthExcludeCompileResult
  issues: AuthExcludeIssue[]
}

export interface AuthExcludeValidation {
  results: AuthExcludeEntryResult[]
  issues: AuthExcludeIssue[]
  errors: AuthExcludeIssue[]
  warnings: AuthExcludeIssue[]
}

export interface AuthExcludeValidateContext {
  authEnabled: boolean
  /** OAuth2 / OIDC redirect URLs used to derive protected callback paths. */
  redirectURLs?: Array<string | null | undefined>
  /** Explicit callback path list; when given it replaces redirect URL derivation. */
  callbackPaths?: string[]
}

export type AuthExcludeValidateInput = boolean | AuthExcludeValidateContext

/**
 * Probe paths used to detect a regexp that matches everything (mirrors
 * `authExcludeRegexpMatchesAll` on the Go side): `/`, `/healthz`, `/a/b`,
 * `/a/b/c`, `/x-y_z`.
 */
export const AUTH_EXCLUDE_MATCH_ALL_PROBES = ['/', '/healthz', '/a/b', '/a/b/c', '/x-y_z']

/** A prefix of `/` or a regex matching every probe path excludes everything -> auth off. */
export function matchesEverything(compiled: AuthExcludeCompileResult): boolean {
  if (!compiled.ok) return false
  // `/` and `*` both infer to the prefix `/` (trailing `*` stripped, empty -> `/`).
  if (compiled.type === 'prefix') return compiled.prefix === '/'
  if (compiled.type === 'regex') {
    const pattern = compiled.pattern
    return pattern !== undefined && AUTH_EXCLUDE_MATCH_ALL_PROBES.every((probe) => pattern.test(probe))
  }
  return false
}

function trimTrailingSlashes(path: string): string {
  return path.replace(/\/+$/, '')
}

/**
 * Whether an entry would swallow an auth callback path. Mirrors
 * `authExcludePathMatchesCallback`: exact ignores one/many trailing slashes,
 * prefix checks `callback has prefix`, regex also probes `callback + "/"`.
 */
function matchesCallbackPath(
  compiled: AuthExcludeCompiledEntry,
  callbackPath: string,
): boolean {
  if (compiled.type === 'exact') {
    return trimTrailingSlashes(compiled.exact ?? '') === trimTrailingSlashes(callbackPath)
  }
  if (compiled.type === 'prefix') {
    return callbackPath.startsWith(compiled.prefix ?? '\u0000')
  }
  const pattern = compiled.pattern
  return pattern !== undefined && (pattern.test(callbackPath) || pattern.test(`${callbackPath}/`))
}

function normalizeValidateContext(input: AuthExcludeValidateInput): {
  authEnabled: boolean
  callbackPaths: string[]
} {
  if (typeof input === 'boolean') {
    return { authEnabled: input, callbackPaths: resolveCallbackPaths() }
  }
  const callbackPaths =
    input.callbackPaths !== undefined
      ? Array.from(
          new Set(
            input.callbackPaths
              .map((path) => (path ?? '').trim())
              .filter((path) => path !== ''),
          ),
        )
      : resolveCallbackPaths(input.redirectURLs)
  return { authEnabled: input.authEnabled, callbackPaths }
}

/**
 * Validate the editor's entries. Returns per-entry results plus a flattened
 * issue list. `error` issues disable saving; `warn` issues are advisory.
 *
 * `authEnabled` may be a boolean (default callback path only) or a context with
 * `redirectURLs` / explicit `callbackPaths` for redirect-aware callback checks.
 */
export function validateEntries(
  entries: AuthExcludePathForm[],
  authEnabled: AuthExcludeValidateInput,
): AuthExcludeValidation {
  const list = Array.isArray(entries) ? entries : []
  const { authEnabled: enabled, callbackPaths } = normalizeValidateContext(authEnabled)

  const issues: AuthExcludeIssue[] = []
  const results: AuthExcludeEntryResult[] = []

  if (!enabled && list.length > 0) {
    issues.push({
      level: 'error',
      code: 'auth_disabled',
      message: '认证未启用，免认证路径不会生效；请启用认证或清空这些路径',
    })
  }

  const seen = new Map<string, number>()

  list.forEach((entry, index) => {
    const entryIssues: AuthExcludeIssue[] = []
    const pushIssue = (issue: Omit<AuthExcludeIssue, 'index'>) => {
      const withIndex: AuthExcludeIssue = { ...issue, index }
      entryIssues.push(withIndex)
      issues.push(withIndex)
    }

    if (!AUTH_EXCLUDE_MATCH_TYPES.includes(entry.match_type)) {
      pushIssue({
        level: 'error',
        code: 'unknown_match_type',
        message: `未知的匹配方式：${entry.match_type}`,
      })
    }

    const compiled = compileEntry(entry)

    if (!compiled.ok) {
      pushIssue({ level: 'error', code: compiled.code, message: compiled.error })
      results.push({ index, entry, compiled, issues: entryIssues })
      return
    }

    for (const callbackPath of callbackPaths) {
      if (matchesCallbackPath(compiled, callbackPath)) {
        pushIssue({
          level: 'error',
          code: 'oauth2_callback',
          message: `会命中认证回调 ${callbackPath}，登录闭环会被断开`,
        })
        break
      }
    }

    if (matchesEverything(compiled)) {
      pushIssue({
        level: 'error',
        code: 'match_all',
        message: '这条规则命中所有路径，等价于关闭认证；请改用更具体的路径，或直接关闭 auth.enabled',
      })
    }

    const key = `${compiled.type}\u0000${compiled.match}`
    const firstIndex = seen.get(key)
    if (firstIndex !== undefined) {
      pushIssue({
        level: 'error',
        code: 'duplicate',
        message: `与第 ${firstIndex + 1} 条重复`,
      })
    } else {
      seen.set(key, index)
    }

    results.push({ index, entry, compiled, issues: entryIssues })
  })

  return {
    results,
    issues,
    errors: issues.filter((issue) => issue.level === 'error'),
    warnings: issues.filter((issue) => issue.level === 'warn'),
  }
}

/** Whether any error-level issue exists (save should be blocked). */
export function hasErrorIssues(validation: AuthExcludeValidation): boolean {
  return validation.errors.length > 0
}

/** Count issues by level across per-entry results / flattened issues. */
export function countIssues(
  validation: AuthExcludeValidation,
  level: 'error' | 'warn',
): number {
  return level === 'error' ? validation.errors.length : validation.warnings.length
}

/** Human label for an effective (already resolved) match type. */
export function typeLabel(type: AuthExcludeResolvedMatchType): string {
  return AUTH_EXCLUDE_TYPE_LABELS[type] ?? type
}

/** Label for the auto-inference chip: `自动 → 前缀匹配`. */
export function autoInferenceLabel(entry: AuthExcludePathForm): string {
  return `自动 → ${typeLabel(effectiveMatchType(entry))}`
}

/** Quote a regex/scalar for YAML only when needed (mirrors the Go side's loose parsing). */
export function yamlScalar(value: string): string {
  const raw = value ?? ''
  if (raw === '') return "''"
  const safe = /^[a-zA-Z0-9_./*^$()[\]|+?\\{}-]+$/.test(raw)
  const reserved = /^(true|false|null|yes|no)$/i.test(raw)
  if (safe && !raw.startsWith('*') && !reserved) return raw
  return `'${raw.replace(/'/g, "''")}'`
}

/**
 * Render the `auth.exclude_paths` YAML snippet (2-space indented as a child of
 * `auth:`). Auto entries use the string shorthand + an inference comment;
 * explicit entries use the `{match, match_type}` mapping.
 */
export function buildAuthYAML(auth: {
  exclude_paths?: AuthExcludePathForm[] | null
}): string {
  const entries = (auth?.exclude_paths ?? []).filter(
    (entry) => (entry.match ?? '').trim() !== '',
  )
  if (entries.length === 0) return '  exclude_paths: []'

  const lines = ['  exclude_paths:']
  for (const entry of entries) {
    const match = (entry.match ?? '').trim()
    const matchType = entry.match_type ?? 'auto'
    if (matchType === 'auto') {
      lines.push(`    - ${yamlScalar(match)}  # auto → ${typeLabel(inferMatchType(match))}`)
    } else {
      lines.push(`    - match: ${yamlScalar(match)}`)
      lines.push(`      match_type: ${matchType}`)
    }
  }
  return lines.join('\n')
}
