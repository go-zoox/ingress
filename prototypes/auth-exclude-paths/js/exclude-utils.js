/**
 * auth.exclude_paths 纯逻辑（浏览器 + Node 共用）
 *
 * 与锁定设计一致：
 * - 只有两种持久化形态：字符串（match_type 省略 = auto）或 { match, match_type }
 * - auto 推断：正则元字符 → regex；结尾 / 或 * → prefix；否则 exact
 * - 只匹配 ctx.Path（不含 query），大小写敏感
 * - 首条命中生效（列表有序）
 * - OAuth2 / OIDC 回调路径不允许被豁免规则命中
 */
(function (root, factory) {
  var api = factory()
  if (typeof module === 'object' && module.exports) module.exports = api
  else root.ExcludeUtils = api
})(typeof globalThis !== 'undefined' ? globalThis : this, function () {
  'use strict'

  // 路径 auto 推断专用的正则元字符集合（刻意不含 *，尾 * 表示前缀）
  var REGEX_META = /[()[\]^$|+?\\]/
  var CANONICAL_BAD = /\/\/|\\|\/\.\.?(\/|$)|\/\.(\/|$)|%2e|%2f|%5c|\u0000/i

  function trim(value) {
    return String(value == null ? '' : value).trim()
  }

  /** auto 模式下，字符串会被解释成哪种匹配方式。 */
  function inferMatchType(value) {
    var raw = trim(value)
    if (!raw) return 'exact'
    if (raw.charAt(0) === '^' || REGEX_META.test(raw)) return 'regex'
    if (raw.charAt(raw.length - 1) === '*' || raw.charAt(raw.length - 1) === '/') return 'prefix'
    return 'exact'
  }

  function effectiveMatchType(entry) {
    var explicit = entry && entry.matchType ? entry.matchType : 'auto'
    if (explicit !== 'auto') return explicit
    return inferMatchType(entry && entry.value)
  }

  function prefixOf(value) {
    var raw = trim(value)
    if (raw.charAt(raw.length - 1) === '*') return raw.slice(0, -1)
    return raw
  }

  function isCanonicalPath(value) {
    var raw = trim(value)
    if (!raw || raw.charAt(0) !== '/') return false
    return !CANONICAL_BAD.test(raw)
  }

  /**
   * 编译单条规则。
   * @returns {{ok: boolean, type: string, match?: string, exact?: string, prefix?: string, pattern?: RegExp, error?: string}}
   */
  function compileEntry(entry) {
    var value = trim(entry && entry.value)
    var type = effectiveMatchType(entry)
    if (!value) {
      return { ok: false, type: type, error: '路径不能为空' }
    }
    if (type === 'regex') {
      try {
        return { ok: true, type: 'regex', match: value, pattern: new RegExp(value) }
      } catch (error) {
        return { ok: false, type: 'regex', error: '正则表达式非法：' + error.message }
      }
    }
    if (!isCanonicalPath(value)) {
      return {
        ok: false,
        type: type,
        error: '路径必须以 / 开头，且不能包含 //、. ..、反斜杠或 %2e / %2f / %5c',
      }
    }
    if (type === 'prefix') {
      var prefix = prefixOf(value)
      return { ok: true, type: 'prefix', match: prefix, prefix: prefix }
    }
    return { ok: true, type: 'exact', match: value, exact: value }
  }

  function matches(compiled, path) {
    if (!compiled || !compiled.ok) return false
    var p = String(path == null ? '' : path)
    if (compiled.type === 'exact') return p === compiled.exact
    if (compiled.type === 'prefix') return p.indexOf(compiled.prefix) === 0
    if (compiled.type === 'regex') {
      compiled.pattern.lastIndex = 0
      return compiled.pattern.test(p)
    }
    return false
  }

  /**
   * 按列表顺序试算一个请求路径。
   * @returns {{status: 'excluded'|'required', index: number, entry: object|null, compiled: object|null}}
   */
  function evaluate(entries, path) {
    var list = entries || []
    for (var i = 0; i < list.length; i++) {
      var compiled = compileEntry(list[i])
      if (compiled.ok && matches(compiled, path)) {
        return { status: 'excluded', index: i, entry: list[i], compiled: compiled }
      }
    }
    return { status: 'required', index: -1, entry: null, compiled: null }
  }

  /** OAuth2 / OIDC 当前生效的回调路径（默认 /oauth2/callback，redirect_url 可覆盖）。 */
  function oauth2CallbackPaths(auth) {
    var oauth2 = (auth && auth.oauth2) || {}
    var redirect = trim(oauth2.redirect_url)
    if (redirect) {
      try {
        return [new URL(redirect).pathname || '/']
      } catch (error) {
        var q = redirect.indexOf('?')
        var path = q >= 0 ? redirect.slice(0, q) : redirect
        if (path.charAt(0) === '/') return [path]
      }
    }
    return ['/oauth2/callback']
  }

  function matchesEverything(compiled) {
    if (!compiled || !compiled.ok) return false
    if (compiled.type === 'prefix' && compiled.prefix === '/') return true
    if (compiled.type === 'exact' && compiled.exact === '/') return false
    if (compiled.type === 'regex') {
      // ^.*$ / ^/.*$ / .* / /.* 等「去掉锚点后就是任意字符」的正则，等价于命中所有路径
      var body = String(compiled.match || '')
        .replace(/^\^/, '')
        .replace(/\$$/, '')
      return body === '.*' || body === '/.*'
    }
    return false
  }

  /**
   * 校验单条规则。ctx: { authType, callbackPaths }
   * 返回 issues: [{level: 'error'|'warn', code, message}]
   */
  function validateEntry(entry, ctx) {
    var issues = []
    var compiled = compileEntry(entry)
    if (!compiled.ok) {
      issues.push({ level: 'error', code: 'invalid', message: compiled.error })
      return { compiled: compiled, issues: issues }
    }
    if (compiled.type !== 'regex' && compiled.match === '') {
      issues.push({ level: 'error', code: 'invalid', message: '路径不能为空' })
      return { compiled: compiled, issues: issues }
    }
    var callbacks = ctx && ctx.callbackPaths ? ctx.callbackPaths : []
    for (var i = 0; i < callbacks.length; i++) {
      if (matches(compiled, callbacks[i])) {
        issues.push({
          level: 'error',
          code: 'oauth2_callback',
          message: '会命中认证回调 ' + callbacks[i] + '，登录闭环会被断开',
        })
      }
    }
    if (matchesEverything(compiled)) {
      issues.push({
        level: 'error',
        code: 'match_all',
        message: '这条规则命中所有路径，等价于关闭认证；请改用更具体的路径，或直接关闭 auth.enabled',
      })
    }
    return { compiled: compiled, issues: issues }
  }

  /**
   * 校验整个列表（含重复检测）。返回逐条结果。
   */
  function validateEntries(entries, ctx) {
    var seen = {}
    return (entries || []).map(function (entry, index) {
      var result = validateEntry(entry, ctx)
      var type = effectiveMatchType(entry)
      var key = type + '\u0000' + trim(entry && entry.value)
      if (seen[key]) {
        result.issues.push({
          level: 'warn',
          code: 'duplicate',
          message: '与第 ' + seen[key] + ' 条重复',
        })
      } else {
        seen[key] = index + 1
      }
      return { entry: entry, index: index, compiled: result.compiled, issues: result.issues }
    })
  }

  function hasErrors(results) {
    return (results || []).some(function (result) {
      return result.issues.some(function (issue) { return issue.level === 'error' })
    })
  }

  function countIssues(results, level) {
    return (results || []).reduce(function (sum, result) {
      return sum + result.issues.filter(function (issue) { return issue.level === level }).length
    }, 0)
  }

  function typeLabel(type) {
    return { auto: '自动识别', exact: '精确', prefix: '前缀', regex: '正则' }[type] || type
  }

  function describe(compiled) {
    if (!compiled || !compiled.ok) return '无效'
    if (compiled.type === 'exact') return '精确 ' + compiled.match
    if (compiled.type === 'prefix') return '前缀 ' + compiled.prefix
    return '正则 /' + compiled.match + '/'
  }

  function yamlScalar(value) {
    var raw = String(value == null ? '' : value)
    if (raw === '') return "''"
    if (/^[a-zA-Z0-9_./*^$()[\]|+?\\{}-]+$/.test(raw) && raw.charAt(0) !== '*' && !/^(true|false|null|yes|no)$/i.test(raw)) {
      return raw
    }
    return "'" + raw.replace(/'/g, "''") + "'"
  }

  /**
   * 生成认证段的 YAML 预览（与后端 schema 对齐）。
   * auto 条目写成字符串 + 注释提示推断结果；显式条目写成 match/match_type。
   */
  function buildAuthYAML(auth) {
    var lines = ['auth:', '  type: ' + (auth.type || 'oauth2')]
    if (auth.type === 'oauth2') {
      var oauth2 = auth.oauth2 || {}
      lines.push('  oauth2:')
      lines.push('    provider: ' + (oauth2.provider || 'github'))
      if (oauth2.client_id) lines.push('    client_id: ' + yamlScalar(oauth2.client_id))
      if (oauth2.redirect_url) lines.push('    redirect_url: ' + yamlScalar(oauth2.redirect_url))
      if (oauth2.scopes && oauth2.scopes.length) lines.push('    scopes: [' + oauth2.scopes.join(', ') + ']')
    } else if (auth.type === 'basic') {
      var users = (auth.basic && auth.basic.users) || []
      lines.push('  basic:')
      lines.push('    users:')
      users.forEach(function (user) {
        lines.push('      - username: ' + yamlScalar(user.username || ''))
      })
    }
    var entries = auth.exclude_paths || []
    lines.push('  exclude_paths:')
    if (!entries.length) {
      lines.push('    []')
      return lines.join('\n')
    }
    entries.forEach(function (entry) {
      var compiled = compileEntry(entry)
      var type = effectiveMatchType(entry)
      if (!entry.matchType || entry.matchType === 'auto') {
        lines.push('    - ' + yamlScalar(entry.value) + '   # 自动 → ' + (compiled.ok ? typeLabel(compiled.type) : '无效'))
      } else {
        lines.push('    - match: ' + yamlScalar(entry.value))
        lines.push('      match_type: ' + type)
      }
    })
    return lines.join('\n')
  }

  return {
    inferMatchType: inferMatchType,
    effectiveMatchType: effectiveMatchType,
    compileEntry: compileEntry,
    matches: matches,
    evaluate: evaluate,
    oauth2CallbackPaths: oauth2CallbackPaths,
    validateEntries: validateEntries,
    hasErrors: hasErrors,
    countIssues: countIssues,
    typeLabel: typeLabel,
    describe: describe,
    buildAuthYAML: buildAuthYAML,
    isCanonicalPath: isCanonicalPath,
  }
})
