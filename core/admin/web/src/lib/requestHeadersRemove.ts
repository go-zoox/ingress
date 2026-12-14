/**
 * Upstream request header removal (`backend.service.request.headers_remove`).
 *
 * Pure and framework-free so the route editor and vitest share the same
 * semantics as the Go side:
 *
 * - header names are case-insensitive (`textproto.CanonicalMIMEHeaderKey`-like
 *   canonicalization, e.g. `x-forwarded-for` -> `X-Forwarded-For`);
 * - applied as the LAST step before the request leaves ingress, after ingress
 *   itself synthesises `X-Real-IP` / `X-Forwarded-*`, so this list is the only
 *   place that can strip those headers;
 * - deleting a header that is not sent is a no-op;
 * - `Host` cannot be removed (rewrite it with `request.host.rewrite`);
 * - a name must satisfy the RFC 7230 token grammar.
 */

/** RFC 7230 `token` grammar (also what Go's `http.Header` accepts as a key). */
export const HEADER_NAME_TOKEN = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/

export type HeadersRemoveIssueLevel = 'error' | 'warning'

export interface HeadersRemoveIssue {
  level: HeadersRemoveIssueLevel
  message: string
  /** 0-based index in the raw list; absent for list-level issues. */
  index?: number
  /** Offending header name as the user typed it (trimmed) when applicable. */
  name?: string
}

export interface HeadersRemovePreset {
  id: 'forwarding' | 'cookie' | 'accept-encoding'
  label: string
  /** Short purpose shown as the button `title` / helper text. */
  description: string
  headers: readonly string[]
}

/** Every forwarding header ingress / go-zoox/proxy may emit. */
export const FORWARDING_HEADERS: readonly string[] = [
  'Forwarded',
  'X-Forwarded-For',
  'X-Forwarded-Proto',
  'X-Forwarded-Host',
  'X-Forwarded-Port',
  'X-Forwarded-Target',
  'X-Real-IP',
  'True-Client-IP',
]

export const HEADERS_REMOVE_PRESETS: readonly HeadersRemovePreset[] = [
  {
    id: 'forwarding',
    label: '全部转发头',
    description: '删除 Forwarded / X-Forwarded-* / X-Real-IP / True-Client-IP，避免向上游透传客户端来源信息。',
    headers: FORWARDING_HEADERS,
  },
  {
    id: 'cookie',
    label: 'Cookie',
    description: '不向上游透传客户端 Cookie（注意：上游若依赖 Cookie 鉴权会失效）。',
    headers: ['Cookie'],
  },
  {
    id: 'accept-encoding',
    label: 'Accept-Encoding',
    description: '让上游按未压缩内容返回（ingress 仍按客户端 Accept-Encoding 协商压缩）。',
    headers: ['Accept-Encoding'],
  },
] as const

export type HeadersRemovePresetId = HeadersRemovePreset['id']

/** Segments that are conventionally written in upper case (`X-Real-IP`). */
const UPPER_SEGMENTS = new Set(['ip'])

/**
 * Canonical header-name spelling: trim, upper-case the first letter of every
 * dash-separated part and keep well-known acronym segments (`IP`) upper case.
 * Invalid token names are returned trimmed but otherwise untouched so
 * validation messages show exactly what the user typed.
 */
export function canonicalHeaderName(name: string): string {
  const value = (name ?? '').trim()
  if (!value) return ''
  if (!HEADER_NAME_TOKEN.test(value)) return value
  return value
    .split('-')
    .map((part) => {
      if (!part) return part
      const lower = part.toLowerCase()
      if (UPPER_SEGMENTS.has(lower)) return lower.toUpperCase()
      return part.charAt(0).toUpperCase() + part.slice(1).toLowerCase()
    })
    .join('-')
}

/**
 * Trim, canonicalize, drop empty rows and dedupe case-insensitively
 * (first occurrence wins, keeping its canonical spelling).
 */
export function normalizeHeadersRemove(list: string[] | null | undefined): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of Array.isArray(list) ? list : []) {
    const canonical = canonicalHeaderName(raw)
    if (!canonical) continue
    const key = canonical.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    out.push(canonical)
  }
  return out
}

/**
 * Validate the raw `headers_remove` list.
 *
 * `headersKeys` are the keys currently present in the sibling
 * `request.headers` KV list; the Go side rejects a name appearing in both.
 */
export function validateHeadersRemove(
  list: string[] | null | undefined,
  headersKeys: string[] | null | undefined = [],
): HeadersRemoveIssue[] {
  const issues: HeadersRemoveIssue[] = []
  const firstIndexByName = new Map<string, number>()
  const siblingKeys = new Set(
    (Array.isArray(headersKeys) ? headersKeys : [])
      .map((key) => (key ?? '').trim().toLowerCase())
      .filter(Boolean),
  )

  const rows = Array.isArray(list) ? list : []
  rows.forEach((raw, index) => {
    const name = (raw ?? '').trim()
    if (!name) return
    const lower = name.toLowerCase()
    const canonical = canonicalHeaderName(name)

    if (!HEADER_NAME_TOKEN.test(name)) {
      issues.push({
        level: 'error',
        index,
        name,
        message: `「${name}」不是合法的请求头名称（RFC 7230 token）`,
      })
    }

    if (lower === 'host') {
      issues.push({
        level: 'error',
        index,
        name,
        message: 'Host 请用上游 Host 重写（request.host.rewrite）而不是删除',
      })
    }

    const firstIndex = firstIndexByName.get(lower)
    if (firstIndex !== undefined) {
      issues.push({
        level: 'error',
        index,
        name,
        message: `重复的请求头 ${canonical}（大小写不敏感，第 ${firstIndex + 1} 行已包含）`,
      })
    } else {
      firstIndexByName.set(lower, index)
    }

    if (siblingKeys.has(lower)) {
      issues.push({
        level: 'error',
        index,
        name,
        message: `同层 headers 与 headers_remove 不能同时包含 ${canonical}`,
      })
    }

    if (lower === 'content-length' || lower === 'transfer-encoding') {
      issues.push({
        level: 'warning',
        index,
        name,
        message: `删除 ${canonical} 对上游无效：该值由传输层根据请求体重新生成`,
      })
    }
  })

  return issues
}

/** Whether any error-level issue exists (saving must be blocked). */
export function hasHeadersRemoveErrors(issues: HeadersRemoveIssue[]): boolean {
  return issues.some((issue) => issue.level === 'error')
}

function resolvePreset(
  preset: HeadersRemovePreset | HeadersRemovePresetId,
): HeadersRemovePreset | undefined {
  if (typeof preset !== 'string') return preset
  return HEADERS_REMOVE_PRESETS.find((item) => item.id === preset)
}

/**
 * Merge a preset into the current list: normalize, ignore duplicates
 * (case-insensitively), keep the existing order and append the missing names.
 */
export function applyPreset(
  list: string[] | null | undefined,
  preset: HeadersRemovePreset | HeadersRemovePresetId,
): string[] {
  const resolved = resolvePreset(preset)
  if (!resolved) return normalizeHeadersRemove(list)
  return normalizeHeadersRemove([...(Array.isArray(list) ? list : []), ...resolved.headers])
}
