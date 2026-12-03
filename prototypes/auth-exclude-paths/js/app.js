(function () {
  'use strict'

  var U = window.ExcludeUtils
  var MOCK = window.MOCK

  var $ = function (sel, root) { return (root || document).querySelector(sel) }
  var $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)) }

  function clone(value) { return JSON.parse(JSON.stringify(value)) }
  function esc(value) {
    return String(value == null ? '' : value).replace(/[&<>"']/g, function (ch) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]
    })
  }

  function findIndexById(rules, id) {
    for (var i = 0; i < rules.length; i++) {
      if (rules[i].id === id) return i
    }
    return -1
  }

  function isService(rule) {
    return Boolean(rule && rule.backend && rule.backend.type === 'service' && rule.backend.service)
  }

  function authOf(rule) {
    return isService(rule) ? (rule.backend.service.auth || null) : null
  }

  function entriesOf(rule) {
    var auth = authOf(rule)
    return auth && auth.exclude_paths ? auth.exclude_paths : []
  }

  function backendSummary(rule) {
    var backend = rule.backend || {}
    if (backend.type === 'redirect') {
      var redirect = backend.redirect || {}
      return 'redirect → ' + (redirect.url || '?') + (redirect.status === 'permanent' ? ' · 301' : ' · 302')
    }
    if (backend.type === 'handler') {
      var handler = backend.handler || {}
      return 'handler → ' + (handler.type || 'static') + (handler.root_dir ? ' (' + handler.root_dir + ')' : '')
    }
    var service = backend.service || {}
    return 'service → ' + (service.name || '?') + (service.port ? ':' + service.port : '')
  }

  function authBadge(rule) {
    var auth = authOf(rule)
    if (!isService(rule)) {
      return '<span class="badge badge-audit">不适用</span><div class="sub-line">handler backend</div>'
    }
    if (!auth || !auth.type) {
      return '<span class="badge badge-audit">无认证</span>'
    }
    var count = (auth.exclude_paths || []).length
    var typeLabel = auth.type === 'oauth2' ? 'OAuth2' : auth.type === 'oidc' ? 'OIDC' : auth.type === 'basic' ? 'Basic' : auth.type.toUpperCase()
    var chip = count > 0
      ? '<span class="chip chip-new" title="' + esc(entriesOf(rule).map(function (entry) { return entry.value }).join('、')) + '">免认证 ' + count + '</span>'
      : ''
    var disabled = auth.enabled === false ? '<div class="sub-line">已临时停用</div>' : ''
    return '<span class="badge ' + (auth.enabled === false ? 'badge-block' : 'badge-exact') + '">' + esc(typeLabel) + '</span>' + chip + disabled
  }

  var SECTION_META = {
    basic: { label: '基础信息', description: 'Host 匹配与规则优先级（列表顺序即匹配顺序）。' },
    backend: { label: 'Backend', description: 'Host 级默认 upstream / handler / redirect 配置。' },
    ip_allowlist: { label: 'IP 白名单', description: '仅名单内的来源 IP 可访问该域名（rules[].waf.allow，由 WAF IP 阶段执行，拦截返回 403）。' },
    connect_proxy: { label: '正向代理', description: 'CONNECT 与 absolute-form 请求的独立上游、目标白名单和资源限制。' },
    paths: { label: 'Path 规则', description: '按 path 前缀覆盖 Host 级 backend；保存 Host 后在列表「Paths」中编辑。' },
    health: { label: '健康检查', description: '上游 service 健康探测（仅 service backend）。' },
    auth: { label: '认证授权', description: '上游 service 访问认证与免认证路径（仅 service backend）。' },
    maintenance: { label: '维护模式', description: 'Host 级上游维护；开启后整站返回 503 并跳过 auth。' },
    upstream: { label: '上游转发', description: 'request / response 改写（Host、路径、头、超时等；仅 service backend）。' },
    cache: { label: '响应缓存', description: 'HTTP 响应缓存 backend.cache（service / handler / redirect）。' },
    security: { label: '安全', description: '覆盖全局 security: 的响应头与 CORS（Host 或 Path 级）。' },
    rate_limit: { label: '路由限流', description: 'rules[].rate_limit 按 Host 规则限流。' },
  }

  var SECTION_IDS = ['basic', 'backend', 'ip_allowlist', 'connect_proxy', 'paths', 'health', 'auth', 'maintenance', 'upstream', 'cache', 'security', 'rate_limit']

  var PRESETS = ['/healthz', '/readyz', '/favicon.ico', '/robots.txt', '/assets/', '/static/*', '^/api/v1/webhook/.*$']

  var state = {
    rules: clone(MOCK.rules),
    baseRules: clone(MOCK.rules),
    dirty: false,
    view: 'routes',
    detailId: null,
    draft: null,
    draftIndex: -1,
    section: 'auth',
    addType: 'auto',
    addValue: '',
    trial: null,
    trialPath: '/assets/app.css',
  }

  // ---------------------------------------------------------------- 路由列表

  function renderRoutes() {
    $('#view-routes').hidden = false
    $('#view-detail').hidden = true
    $('#rules-tbody').innerHTML = state.rules.map(function (rule, index) {
      var enabled = rule.enabled !== false
      var pathCount = (rule.paths || []).length
      return [
        '<tr data-id="' + esc(rule.id) + '" class="' + (enabled ? '' : 'row-muted') + '">',
        '  <td class="col-drag"><span class="row-drag-handle" title="拖拽排序（原型未实现）">⋮⋮</span></td>',
        '  <td class="col-idx">' + (index + 1) + '</td>',
        '  <td><span class="badge ' + (enabled ? 'badge-exact' : 'badge-block') + '">' + (enabled ? '启用' : '禁用') + '</span></td>',
        '  <td><button type="button" class="host-link" data-detail="' + esc(rule.id) + '" title="查看路由详情"><code>' + esc(rule.host) + '</code></button></td>',
        '  <td>' + esc(rule.host_type || 'auto') + '</td>',
        '  <td class="backend-cell" title="' + esc(backendSummary(rule)) + '">' + esc(backendSummary(rule)) + '</td>',
        '  <td>' + authBadge(rule) + '</td>',
        '  <td>' + (pathCount > 0 ? pathCount + ' 条' : '<span class="muted">—</span>') + '</td>',
        '  <td><div class="row-actions">',
        '    <button type="button" class="action-link" data-edit="' + esc(rule.id) + '">编辑</button>',
        '    <button type="button" class="action-link" data-detail="' + esc(rule.id) + '">详情</button>',
        '  </div></td>',
        '</tr>',
      ].join('')
    }).join('')

    $('#dirty-badge').hidden = !state.dirty
    $('#btn-publish').disabled = !state.dirty
    $('#rules-sub').textContent = state.rules.length + ' 条规则'
  }

  // ---------------------------------------------------------------- 路由详情

  function showDetail(id) {
    var index = findIndexById(state.rules, id)
    if (index < 0) return
    var rule = state.rules[index]
    state.view = 'detail'
    state.detailId = id
    $('#view-routes').hidden = true
    $('#view-detail').hidden = false

    var auth = authOf(rule)
    var entries = entriesOf(rule)
    var detailRows = entries.map(function (entry, i) {
      var compiled = U.compileEntry(entry)
      var type = U.effectiveMatchType(entry)
      return [
        '<div class="detail-path-row">',
        '  <span class="idx">' + (i + 1) + '</span>',
        '  <code title="' + esc(entry.value) + '">' + esc(entry.value) + '</code>',
        '  <span class="muted">' + esc(U.typeLabel(type)) + '</span>',
        '  <span class="muted">' + (compiled.ok ? esc(U.describe(compiled)) : '<span class="text-danger">无效</span>') + '</span>',
        '  <span class="muted">' + (entry.matchType === 'auto' || !entry.matchType ? '自动识别' : '显式指定') + '</span>',
        '</div>',
      ].join('')
    }).join('')

    var authRow = '<span class="badge badge-audit">无认证</span>'
    if (isService(rule) && auth && auth.type) {
      authRow = '<span class="badge badge-exact">' + esc(auth.type) + '</span>'
      if (auth.enabled === false) authRow += ' <span class="badge badge-block">已停用</span>'
      authRow += ' · 免认证 <strong>' + entries.length + '</strong> 条'
    }

    var panelBody
    if (!isService(rule)) {
      panelBody = '<div class="callout callout-info"><span class="callout-dot"></span><div>handler / redirect backend 不使用 <code>backend.service.auth</code>，因此没有免认证路径。</div></div>'
    } else if (!auth || !auth.type) {
      panelBody = '<div class="callout callout-info"><span class="callout-dot"></span><div>该路由未开启认证，所有路径默认公开；如需整站认证，请先在「编辑路由 → 认证授权」中选择认证类型。</div></div>'
    } else if (entries.length === 0) {
      panelBody = '<div class="callout callout-info"><span class="callout-dot"></span><div>未配置免认证路径：该域名下所有请求都需要先通过 ' + esc(auth.type) + ' 认证。</div></div>'
    } else {
      panelBody = [
        '<div class="detail-path-list">' + detailRows + '</div>',
        '<p class="form-hint" style="padding:12px 0 0">列表顺序即匹配顺序，首条命中生效；只跳过认证阶段，WAF / 限流 / 封禁 / 维护模式仍会执行。</p>',
      ].join('')
    }

    $('#view-detail').innerHTML = [
      '<button type="button" class="btn btn-sm btn-ghost detail-back" data-act="back-routes">← 返回路由列表</button>',
      '<header class="page-header">',
      '  <div>',
      '    <h1><code>' + esc(rule.host) + '</code></h1>',
      '    <p>路由详情 · 配置概览与认证免认证路径（模拟数据）</p>',
      '  </div>',
      '  <div class="actions">',
      '    <button type="button" class="btn btn-sm" data-edit="' + esc(rule.id) + '">编辑路由</button>',
      '  </div>',
      '</header>',
      '<div class="panel">',
      '  <div class="panel-head"><h2>配置概览</h2></div>',
      '  <div class="panel-body">',
      '    <dl class="detail-kv">',
      '      <dt>Host</dt><dd><code>' + esc(rule.host) + '</code></dd>',
      '      <dt>Backend</dt><dd>' + esc(backendSummary(rule)) + '</dd>',
      '      <dt>认证</dt><dd>' + authRow + '</dd>',
      '      <dt>Paths</dt><dd>' + ((rule.paths || []).length ? esc((rule.paths || []).map(function (p) { return p.path }).join('、')) : '<span class="muted">—</span>') + '</dd>',
      '      <dt>限流</dt><dd>' + (rule.rate_limit ? esc(rule.rate_limit.requests + ' / ' + rule.rate_limit.period + 's') : '<span class="muted">—</span>') + '</dd>',
      '    </dl>',
      '  </div>',
      '</div>',
      '<div class="panel">',
      '  <div class="panel-head"><h2>免认证路径 <code style="font-size:11px;color:var(--text-dim)">auth.exclude_paths</code></h2>',
      '    <span class="panel-sub">只跳过认证阶段</span></div>',
      '  <div class="panel-body">' + panelBody + '</div>',
      '</div>',
    ].join('')
  }

  // ---------------------------------------------------------------- 编辑抽屉

  function openEditor(ruleId) {
    var index = findIndexById(state.rules, ruleId)
    if (index < 0) return
    state.draftIndex = index
    state.draft = clone(state.rules[index])
    state.section = 'auth'
    state.trial = null
    renderDrawer()
  }

  function renderDrawer() {
    var draft = state.draft
    $('#drawer-root').innerHTML = [
      '<div class="drawer-overlay" id="rule-drawer" data-overlay="rule">',
      '  <aside class="drawer" role="dialog" aria-modal="true" aria-labelledby="rule-drawer-title">',
      '    <div class="drawer-head">',
      '      <h2 id="rule-drawer-title">编辑路由规则 <span class="head-sub">#' + (state.draftIndex + 1) + ' · ' + esc(draft.host) + '</span></h2>',
      '      <button type="button" class="drawer-close" data-act="close-drawer" aria-label="关闭">×</button>',
      '    </div>',
      '    <div class="drawer-body" id="drawer-body"></div>',
      '    <div class="drawer-foot">',
      '      <span class="foot-note">保存 = 写入内存配置；保存并发布 reload 后才生效</span>',
      '      <button type="button" class="btn" data-act="close-drawer">取消</button>',
      '      <button type="button" class="btn btn-primary" id="drawer-save">保存（未发布）</button>',
      '    </div>',
      '  </aside>',
      '</div>',
    ].join('')
    renderDrawerBody()
  }

  function sectionBadge(id) {
    var draft = state.draft
    if (id === 'auth') {
      var auth = authOf(draft)
      if (auth && auth.type) {
        var count = (auth.exclude_paths || []).length
        return auth.type + (count > 0 ? ' · ' + count : '')
      }
      return ''
    }
    if (id === 'paths') {
      var n = (draft.paths || []).length
      return n > 0 ? String(n) : ''
    }
    return ''
  }

  function renderDrawerBody() {
    var body = $('#drawer-body')
    if (!body) return
    var draft = state.draft
    var meta = SECTION_META[state.section]
    var nav = SECTION_IDS.map(function (id) {
      var badge = sectionBadge(id)
      return [
        '<button type="button" class="entity-form-tab ' + (state.section === id ? 'active' : '') + '" data-section="' + id + '">',
        '  <span>' + esc(SECTION_META[id].label) + '</span>',
        badge ? '  <em class="entity-form-badge">' + esc(badge) + '</em>' : '',
        '</button>',
      ].join('')
    }).join('')

    var panelContent
    if (state.section === 'auth') {
      panelContent = isService(draft) ? renderAuthSection(draft) : '<div class="callout callout-info"><span class="callout-dot"></span><div>认证授权仅适用于 service backend；当前 backend 为 <code>' + esc(draft.backend && draft.backend.type) + '</code>。</div></div>'
    } else {
      panelContent = '<div class="callout callout-info"><span class="callout-dot"></span><div>「' + esc(SECTION_META[state.section].label) + '」分区沿用现有控制台表单；本原型只覆盖认证授权分区的新增「免认证路径」编辑。</div></div>'
    }

    body.innerHTML = [
      '<div class="entity-form-layout">',
      '  <aside class="entity-form-nav" aria-label="表单分区">' + nav + '</aside>',
      '  <div class="entity-form-panel">',
      '    <div class="entity-form-panel-head"><h3>' + esc(meta.label) + '</h3><p>' + esc(meta.description) + '</p></div>',
      '    <div class="entity-form-panel-body">' + panelContent + '</div>',
      '  </div>',
      '</div>',
    ].join('')
    refreshAuthUI()
  }

  function authTypeOptions(selected) {
    var options = [
      { value: '', label: '无认证' },
      { value: 'basic', label: 'Basic Auth' },
      { value: 'bearer', label: 'Bearer Token' },
      { value: 'oauth2', label: 'OAuth2' },
      { value: 'jwt', label: 'JWT' },
      { value: 'oidc', label: 'OIDC' },
    ]
    return options.map(function (option) {
      return '<option value="' + option.value + '"' + (selected === option.value ? ' selected' : '') + '>' + option.label + '</option>'
    }).join('')
  }

  function renderAuthSection(rule) {
    var auth = authOf(rule) || {}
    var entries = auth.exclude_paths || []
    var isOAuth = auth.type === 'oauth2' || auth.type === 'oidc'

    var typeFields = ''
    if (auth.type === 'oauth2') {
      typeFields = [
        '<label class="form-field"><span>Provider</span><select id="auth-provider">',
        ['github', 'gitlab', 'google', 'microsoft', 'feishu', 'doreamon', 'auth0', 'okta'].map(function (provider) {
          return '<option value="' + provider + '"' + ((auth.oauth2 && auth.oauth2.provider) === provider ? ' selected' : '') + '>' + provider + '</option>'
        }).join(''),
        '</select></label>',
        '<label class="form-field"><span>Client ID</span><input type="text" id="auth-client-id" class="mono" value="' + esc(auth.oauth2 && auth.oauth2.client_id) + '"></label>',
        '<label class="form-field"><span>Redirect URL（可选）</span><input type="text" id="auth-redirect-url" class="mono" placeholder="留空自动生成 /oauth2/callback" value="' + esc(auth.oauth2 && auth.oauth2.redirect_url) + '"></label>',
      ].join('')
    } else if (auth.type === 'basic') {
      typeFields = '<label class="form-field"><span>用户名</span><input type="text" value="' + esc(auth.basic && auth.basic.users && auth.basic.users[0] && auth.basic.users[0].username) + '"></label>'
    } else if (auth.type) {
      typeFields = '<p class="form-hint" style="padding:0">当前为 ' + esc(auth.type) + ' 认证；原型只展开 OAuth2 / Basic 的凭证字段。</p>'
    }

    var rows = entries.map(function (entry, i) {
      return [
        '<div class="exclude-row" data-index="' + i + '" data-state="ok">',
        '  <span class="exclude-grip" title="拖拽排序（原型用 ↑ ↓）">⋮⋮</span>',
        '  <span class="exclude-order">' + (i + 1) + '</span>',
        '  <input class="exclude-input" data-field="value" spellcheck="false" aria-label="免认证路径 ' + (i + 1) + '" value="' + esc(entry.value) + '">',
        '  <select class="exclude-type" data-field="matchType" aria-label="第 ' + (i + 1) + ' 条匹配方式">',
        ['auto', 'exact', 'prefix', 'regex'].map(function (type) {
          return '<option value="' + type + '"' + ((entry.matchType || 'auto') === type ? ' selected' : '') + '>' + U.typeLabel(type) + '</option>'
        }).join(''),
        '  </select>',
        '  <span class="exclude-type-chip" data-role="type-chip"></span>',
        '  <div class="exclude-row-actions">',
        '    <button type="button" class="icon-btn" data-act="up" title="上移" aria-label="上移">↑</button>',
        '    <button type="button" class="icon-btn" data-act="down" title="下移" aria-label="下移">↓</button>',
        '    <button type="button" class="icon-btn is-danger" data-act="remove" title="删除" aria-label="删除">✕</button>',
        '  </div>',
        '  <div class="exclude-issues" data-role="issues"></div>',
        '</div>',
      ].join('')
    }).join('')

    var list = entries.length
      ? '<div class="exclude-list">' + rows + '</div>'
      : '<div class="exclude-empty">尚未配置免认证路径：该域名下所有请求都需要先通过认证。<br><button type="button" class="btn btn-sm" id="btn-add-exclude-empty" data-act="open-add">+ 添加第一条</button></div>'

    var trial = state.trial
      ? trialResultHtml(state.trial)
      : '<div class="trial-placeholder">输入一个请求路径，查看是否命中免认证规则（未命中则要求认证）。</div>'

    return [
      '<div class="auth-section">',
      '  <div class="auth-basics">',
      '    <div class="form-grid form-grid--2">',
      '      <label class="form-field"><span>认证类型 <code style="font-size:10.5px;color:var(--text-dim)">auth.type</code></span><select id="auth-type">' + authTypeOptions(auth.type || '') + '</select></label>',
      '      <div class="form-field"><span>认证开关</span><label class="switch-row"><input type="checkbox" id="auth-enabled"' + (auth.enabled !== false ? ' checked' : '') + '><span class="switch-track"></span>启用认证 <code style="font-size:10.5px;color:var(--text-dim)">auth.enabled</code></label></div>',
      '    </div>',
      typeFields ? '    <div class="form-grid form-grid--2">' + typeFields + '</div>' : '',
      '  </div>',
      '  <div class="exclude-block">',
      '    <div class="exclude-head">',
      '      <div>',
      '        <h4>免认证路径<code>auth.exclude_paths</code><span class="count-badge" id="exclude-count">' + entries.length + ' 条</span></h4>',
      '        <p>只有命中的请求路径跳过认证；列表顺序即匹配顺序，首条命中生效。</p>',
      '      </div>',
      '      <button type="button" class="btn btn-sm btn-primary" data-act="open-add"' + (auth.type ? '' : ' disabled title="先选择认证类型"') + '>+ 添加路径</button>',
      '    </div>',
      '    <div class="callout callout-info"><span class="callout-dot"></span><div>只跳过<strong>认证阶段</strong>：封禁名单、限流、WAF、维护模式、IP 白名单与安全响应头仍然生效。路径只匹配 <code>ctx.Path</code>（不含 query、大小写敏感），非规范路径（<code>//</code>、<code>..</code>、<code>%2f</code> 等）不会被豁免。</div></div>',
      '    ' + list,
      '    <div class="preset-row" id="preset-row"><span>常用：</span>' + PRESETS.map(function (preset) {
        return '<span class="chip" data-preset="' + esc(preset) + '">' + esc(preset) + '</span>'
      }).join('') + '</div>',
      '    <div class="validation-summary" id="validation-summary"></div>',
      '  </div>',
      '  <div class="trial-panel">',
      '    <div class="trial-head"><h4>认证试算</h4><span>只判断认证阶段</span></div>',
      '    <div class="trial-form"><input id="trial-path" class="mono" spellcheck="false" placeholder="/assets/app.css" value="' + esc(state.trialPath) + '"><button type="button" class="btn btn-sm btn-primary" id="trial-run">试算</button></div>',
      '    <div id="trial-result">' + trial + '</div>',
      '  </div>',
      '  <details class="yaml-panel"><summary>查看将写入的 YAML 片段</summary><pre id="yaml-preview"></pre></details>',
      '</div>',
    ].join('')
  }

  function collectAuthIssues(auth) {
    var entries = (auth && auth.exclude_paths) || []
    var typed = Boolean(auth && (auth.type === 'oauth2' || auth.type === 'oidc'))
    var ctx = { authType: auth && auth.type, callbackPaths: typed ? U.oauth2CallbackPaths(auth) : [] }
    var results = U.validateEntries(entries, ctx)
    var global = []
    if (!auth || !auth.type) {
      if (entries.length) {
        global.push({ level: 'error', code: 'no_type', message: '认证类型为空时配置免认证路径不会生效；请先选择认证类型或删除这些路径' })
      }
    }
    if (auth && auth.enabled === false && entries.length) {
      global.push({ level: 'error', code: 'disabled', message: 'auth.enabled=false 时免认证路径不会生效；请先启用认证或删除这些路径' })
    }
    return { results: results, global: global, typed: typed }
  }

  function refreshAuthUI() {
    if (!state.draft) return
    var auth = authOf(state.draft) || {}
    var entries = auth.exclude_paths || []
    var issues = collectAuthIssues(auth)
    var errors = U.countIssues(issues.results, 'error') + issues.global.filter(function (issue) { return issue.level === 'error' }).length
    var warns = U.countIssues(issues.results, 'warn') + issues.global.filter(function (issue) { return issue.level === 'warn' }).length

    $$('#rule-drawer .exclude-row').forEach(function (rowEl, i) {
      var result = issues.results[i]
      if (!result) return
      var hasError = result.issues.some(function (issue) { return issue.level === 'error' })
      var hasWarn = result.issues.some(function (issue) { return issue.level === 'warn' })
      rowEl.dataset.state = hasError ? 'error' : hasWarn ? 'warn' : 'ok'
      var entry = entries[i]
      var chip = $('[data-role="type-chip"]', rowEl)
      if (chip) {
        var type = U.effectiveMatchType(entry)
        if (!entry.matchType || entry.matchType === 'auto') {
          chip.className = 'exclude-type-chip is-auto'
          chip.textContent = result.compiled.ok ? '自动 → ' + U.typeLabel(type) : '自动 → 无效'
        } else {
          chip.className = 'exclude-type-chip'
          chip.textContent = U.typeLabel(type)
        }
      }
      var issueEl = $('[data-role="issues"]', rowEl)
      if (issueEl) {
        issueEl.innerHTML = result.issues.map(function (issue) {
          return '<div class="issue-line is-' + issue.level + '"><span class="issue-tag">' + (issue.level === 'error' ? '错误' : '提示') + '</span><span>' + esc(issue.message) + '</span></div>'
        }).join('')
      }
      var up = $('[data-act="up"]', rowEl)
      var down = $('[data-act="down"]', rowEl)
      if (up) up.disabled = i === 0
      if (down) down.disabled = i === entries.length - 1
    })

    var countEl = $('#exclude-count')
    if (countEl) countEl.textContent = entries.length + ' 条'

    var summary = $('#validation-summary')
    if (summary) {
      var allErrors = issues.global.concat([])
      var messages = issues.global.map(function (issue) { return issue.message })
      var level = errors > 0 ? 'error' : warns > 0 ? 'warn' : 'ok'
      summary.className = 'validation-summary is-' + level
      if (errors > 0) {
        summary.textContent = '存在 ' + errors + ' 个错误，保存已禁用' + (messages.length ? '：' + messages.join('；') : '') + '。'
      } else if (warns > 0) {
        summary.textContent = '校验通过，有 ' + warns + ' 条提示（不阻塞保存）。'
      } else if (!auth.type) {
        summary.textContent = '选择认证类型后即可添加免认证路径。'
      } else {
        summary.textContent = '校验通过 · 认证回调不会被误豁免' + (issues.typed ? '' : '（当前认证类型不打回调冲突检查）') + '。'
      }
      void allErrors
    }

    var save = $('#drawer-save')
    if (save) save.disabled = errors > 0

    var pre = $('#yaml-preview')
    if (pre) pre.innerHTML = yamlHighlight(U.buildAuthYAML(auth))
  }

  function yamlHighlight(text) {
    return String(text).split('\n').map(function (line) {
      var comment = ''
      var hash = line.indexOf(' #')
      if (hash >= 0) {
        comment = line.slice(hash)
        line = line.slice(0, hash)
      }
      var match = line.match(/^(\s*)([A-Za-z_]+):(.*)$/)
      var body = match
        ? match[1] + '<span class="y-key">' + esc(match[2]) + ':</span>' + esc(match[3])
        : esc(line)
      if (comment) body += '<span class="y-comment">' + esc(comment) + '</span>'
      return body
    }).join('\n')
  }

  function trialResultHtml(trial) {
    var result = trial.result
    if (!result) return ''
    var path = esc(trial.path)
    if (result.status === 'excluded') {
      var entry = result.entry || {}
      var type = U.effectiveMatchType(entry)
      return [
        '<div class="trial-result is-excluded">',
        '  <div class="trial-verdict">✓ 免认证 · 直接转发上游 <span class="badge badge-exact">跳过认证</span></div>',
        '  <div>请求路径：<code>' + path + '</code></div>',
        '  <div>命中规则：第 ' + (result.index + 1) + ' 条 <code>' + esc(entry.value) + '</code>（' + (entry.matchType === 'auto' || !entry.matchType ? '自动 → ' : '') + esc(U.typeLabel(type)) + '）</div>',
        '  <div class="muted">封禁 / 限流 / WAF / 维护模式仍会先执行；访问日志标记 <code>auth_skip=1</code>。</div>',
        '</div>',
      ].join('')
    }
    return [
      '<div class="trial-result is-required">',
      '  <div class="trial-verdict">需要认证 <span class="badge badge-block">未命中免认证路径</span></div>',
      '  <div>请求路径：<code>' + path + '</code></div>',
      '  <div>未登录会 302 到认证登录页；回调路径 <code>/oauth2/callback</code> 不会被豁免规则误命中。</div>',
      '</div>',
    ].join('')
  }

  // ---------------------------------------------------------------- 添加路径弹窗

  function openAddModal() {
    state.addType = 'auto'
    state.addValue = ''
    $('#modal-root').innerHTML = [
      '<div class="modal-overlay" id="add-modal" data-overlay="add">',
      '  <div class="modal" role="dialog" aria-modal="true" aria-labelledby="add-title">',
      '    <header><h2 id="add-title">添加免认证路径</h2><button type="button" class="drawer-close" data-act="close-add" aria-label="关闭">×</button></header>',
      '    <div class="modal-body">',
      '      <label class="form-field"><span>路径 / 正则</span><input type="text" id="add-value" class="mono" spellcheck="false" placeholder="如 /healthz、/assets/、^/api/v1/webhook/.*$" autofocus></label>',
      '      <div>',
      '        <div class="form-field"><span>匹配方式</span></div>',
      '        <div class="segmented" id="add-type">',
      ['auto', 'exact', 'prefix', 'regex'].map(function (type) {
        return '<button type="button" class="seg' + (type === 'auto' ? ' active' : '') + '" data-add-type="' + type + '">' + U.typeLabel(type) + (type === 'auto' ? '（推荐）' : '') + '</button>'
      }).join(''),
      '        </div>',
      '      </div>',
      '      <p class="add-preview" id="add-preview">自动识别：正则元字符 → 正则；结尾 <code>/</code> 或 <code>*</code> → 前缀；否则精确匹配。</p>',
      '      <p class="field-error" id="add-error" hidden></p>',
      '      <div>',
      '        <div class="form-field"><span>常用路径</span></div>',
      '        <div class="preset-row">' + PRESETS.map(function (preset) {
        return '<span class="chip" data-add-preset="' + esc(preset) + '">' + esc(preset) + '</span>'
      }).join('') + '</div>',
      '      </div>',
      '    </div>',
      '    <footer><button type="button" class="btn" data-act="close-add">取消</button><button type="button" class="btn btn-primary" id="add-submit">添加</button></footer>',
      '  </div>',
      '</div>',
    ].join('')
    var input = $('#add-value')
    if (input && input.focus) input.focus()
    updateAddPreview()
  }

  function closeAddModal() {
    $('#modal-root').innerHTML = ''
  }

  function addEntryIssues(entry) {
    var auth = authOf(state.draft) || {}
    var entries = auth.exclude_paths || []
    var typed = auth.type === 'oauth2' || auth.type === 'oidc'
    var ctx = { authType: auth.type, callbackPaths: typed ? U.oauth2CallbackPaths(auth) : [] }
    var validate = U.validateEntries([entry], ctx)[0]
    var issues = validate.issues.slice()
    var value = String(entry.value || '').trim()
    var type = U.effectiveMatchType(entry)
    entries.forEach(function (existing) {
      if (String(existing.value || '').trim() === value && U.effectiveMatchType(existing) === type) {
        issues.push({ level: 'error', code: 'duplicate', message: '列表中已存在相同路径与匹配方式' })
      }
    })
    return issues
  }

  function updateAddPreview() {
    var preview = $('#add-preview')
    var errorEl = $('#add-error')
    var submit = $('#add-submit')
    if (!preview) return
    var entry = { value: state.addValue, matchType: state.addType }
    var compiled = U.compileEntry(entry)
    if (!state.addValue.trim()) {
      preview.innerHTML = '自动识别：正则元字符 → 正则；结尾 <code>/</code> 或 <code>*</code> → 前缀；否则精确匹配。'
      if (errorEl) errorEl.hidden = true
      if (submit) submit.disabled = true
      return
    }
    if (!compiled.ok) {
      preview.innerHTML = '无法解析这条规则。'
    } else {
      var prefixNote = ''
      if (state.addType === 'auto') {
        prefixNote = '（自动识别为 ' + U.typeLabel(compiled.type) + '）'
      }
      preview.innerHTML = '将按 <strong>' + esc(U.typeLabel(compiled.type)) + '</strong> 匹配：<code>' + esc(U.describe(compiled)) + '</code>' + prefixNote
    }
    var issues = addEntryIssues(entry)
    var errors = issues.filter(function (issue) { return issue.level === 'error' })
    if (errorEl) {
      errorEl.hidden = errors.length === 0
      errorEl.textContent = errors.map(function (issue) { return issue.message }).join('；')
    }
    if (submit) submit.disabled = errors.length > 0
  }

  function submitAdd() {
    var entry = { value: state.addValue.trim(), matchType: state.addType }
    var issues = addEntryIssues(entry)
    if (issues.some(function (issue) { return issue.level === 'error' })) {
      updateAddPreview()
      return
    }
    var auth = authOf(state.draft)
    if (!auth) return
    if (!auth.exclude_paths) auth.exclude_paths = []
    auth.exclude_paths.push(entry)
    closeAddModal()
    renderDrawerBody()
    var inputs = $$('.exclude-input')
    var last = inputs[inputs.length - 1]
    if (last && last.focus) last.focus()
  }

  // ---------------------------------------------------------------- 操作

  function addPreset(value) {
    var auth = authOf(state.draft)
    if (!auth) return
    if (!auth.type) {
      toast('请先选择认证类型', 'error')
      return
    }
    var entries = auth.exclude_paths || (auth.exclude_paths = [])
    var exists = entries.some(function (entry) {
      return String(entry.value).trim() === value
    })
    if (exists) {
      toast('已经添加过 ' + value)
      return
    }
    entries.push({ value: value, matchType: 'auto' })
    renderDrawerBody()
    toast('已添加 ' + value + '（未保存）')
  }

  function removeEntry(index) {
    var auth = authOf(state.draft)
    if (!auth || !auth.exclude_paths) return
    auth.exclude_paths.splice(index, 1)
    renderDrawerBody()
  }

  function moveEntry(index, delta) {
    var auth = authOf(state.draft)
    if (!auth || !auth.exclude_paths) return
    var target = index + delta
    if (target < 0 || target >= auth.exclude_paths.length) return
    var moved = auth.exclude_paths.splice(index, 1)[0]
    auth.exclude_paths.splice(target, 0, moved)
    renderDrawerBody()
  }

  function closeDrawer() {
    $('#drawer-root').innerHTML = ''
    state.draft = null
    state.draftIndex = -1
    state.trial = null
  }

  function saveDraft() {
    if (!state.draft) return
    var auth = authOf(state.draft)
    var issues = collectAuthIssues(auth || {})
    var errors = U.countIssues(issues.results, 'error') + issues.global.filter(function (issue) { return issue.level === 'error' }).length
    if (errors > 0) {
      toast('存在 ' + errors + ' 个错误，无法保存；请先修复红框标出的规则', 'error')
      return
    }
    var count = entriesOf(state.draft).length
    state.rules[state.draftIndex] = clone(state.draft)
    state.dirty = true
    closeDrawer()
    renderRoutes()
    toast('已保存 · ' + count + ' 条免认证路径（未发布）')
  }

  // ---------------------------------------------------------------- 保存并发布

  function changedRules() {
    var out = []
    state.rules.forEach(function (rule, index) {
      var before = state.baseRules[index]
      if (!before) return
      if (JSON.stringify(entriesOf(rule)) !== JSON.stringify(entriesOf(before))) {
        out.push({ index: index, rule: rule, before: before })
      }
    })
    return out
  }

  function diffLines(oldLines, newLines) {
    var m = oldLines.length
    var n = newLines.length
    var dp = []
    for (var i = 0; i <= m; i++) {
      dp.push(new Array(n + 1).fill(0))
    }
    for (var a = m - 1; a >= 0; a--) {
      for (var b = n - 1; b >= 0; b--) {
        dp[a][b] = oldLines[a] === newLines[b] ? dp[a + 1][b + 1] + 1 : Math.max(dp[a + 1][b], dp[a][b + 1])
      }
    }
    var out = []
    var i2 = 0
    var j2 = 0
    while (i2 < m && j2 < n) {
      if (oldLines[i2] === newLines[j2]) {
        out.push({ type: 'ctx', text: oldLines[i2] })
        i2++
        j2++
      } else if (dp[i2 + 1][j2] >= dp[i2][j2 + 1]) {
        out.push({ type: 'del', text: oldLines[i2] })
        i2++
      } else {
        out.push({ type: 'add', text: newLines[j2] })
        j2++
      }
    }
    while (i2 < m) { out.push({ type: 'del', text: oldLines[i2] }); i2++ }
    while (j2 < n) { out.push({ type: 'add', text: newLines[j2] }); j2++ }
    return out
  }

  function buildDiffHtml() {
    var changes = changedRules()
    if (!changes.length) {
      return '<span class="diff-ctx">（没有变更）</span>'
    }
    return changes.map(function (change) {
      var beforeEntries = entriesOf(change.before)
      var afterEntries = entriesOf(change.rule)
      var oldLines = beforeEntries.map(function (entry) {
        return '  - ' + entry.value + (entry.matchType && entry.matchType !== 'auto' ? '  [' + entry.matchType + ']' : '')
      })
      var newLines = afterEntries.map(function (entry) {
        return '  - ' + entry.value + (entry.matchType && entry.matchType !== 'auto' ? '  [' + entry.matchType + ']' : '')
      })
      var header = '@@ rules[' + (change.index + 1) + '] ' + change.rule.host + ' › backend.service.auth.exclude_paths'
      var diff = diffLines(oldLines, newLines).map(function (line) {
        var cls = line.type === 'add' ? 'diff-add' : line.type === 'del' ? 'diff-del' : 'diff-ctx'
        var sign = line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' '
        return '<span class="' + cls + '">' + esc(sign + ' ' + line.text) + '</span>'
      }).join('\n')
      return '<span class="diff-ctx">' + esc(header) + '</span>\n' + diff
    }).join('\n\n')
  }

  function openPublishModal() {
    if (!state.dirty) return
    state.publishing = false
    $('#modal-root').innerHTML = [
      '<div class="modal-overlay" id="publish-modal" data-overlay="publish">',
      '  <div class="modal" role="dialog" aria-modal="true" aria-labelledby="publish-title" style="width:min(720px,100%)">',
      '    <header><h2 id="publish-title">保存并发布</h2><button type="button" class="drawer-close" data-act="close-publish" aria-label="关闭">×</button></header>',
      '    <div class="modal-body">',
      '      <div class="callout callout-info"><span class="callout-dot"></span><div>发布链路：校验 <code>ingress validate</code> → 写入 <code>ingress.yaml</code> → 触发 reload → 新配置生效。原型为模拟流程。</div></div>',
      '      <div class="publish-steps">',
      '        <div class="step"><span class="step-dot"></span>校验配置（exclude_paths 编译 + 回调冲突检查）</div>',
      '        <div class="step"><span class="step-dot"></span>写入配置文件并记录 revision</div>',
      '        <div class="step"><span class="step-dot"></span>reload：重新编译路由 / 认证 / WAF / 限流</div>',
      '        <div class="step"><span class="step-dot"></span>新请求按新免认证路径判定，访问日志标记 auth_skip=1</div>',
      '      </div>',
      '      <div class="publish-warn">发布触发 reload 会清空响应缓存并重置限流计数；生产环境建议低峰操作。已建立的认证会话不受影响，下一次请求才按新的免认证路径判定。</div>',
      '      <div>',
      '        <div class="form-field"><span>本次变更 diff（原型简化展示 exclude_paths）</span></div>',
      '        <pre class="diff-pre" id="publish-diff">' + buildDiffHtml() + '</pre>',
      '      </div>',
      '    </div>',
      '    <footer><button type="button" class="btn" data-act="close-publish">取消</button><button type="button" class="btn btn-primary" id="publish-confirm">保存并发布</button></footer>',
      '  </div>',
      '</div>',
    ].join('')
  }

  function closePublishModal() {
    if (state.publishing) return
    $('#modal-root').innerHTML = ''
  }

  function confirmPublish() {
    if (state.publishing) return
    var button = $('#publish-confirm')
    state.publishing = true
    if (button) {
      button.disabled = true
      button.textContent = '发布中…'
    }
    window.setTimeout(function () {
      state.baseRules = clone(state.rules)
      state.dirty = false
      state.publishing = false
      $('#modal-root').innerHTML = ''
      renderRoutes()
      toast('已发布 · reload 完成，认证免认证路径已生效')
    }, 750)
  }

  // ---------------------------------------------------------------- 路由 / 视图

  function showRoutes() {
    state.view = 'routes'
    renderRoutes()
  }

  function applyHash() {
    var hash = String(location.hash || '').replace(/^#/, '')
    if (!hash) {
      showRoutes()
      return
    }
    var params = {}
    hash.split('&').forEach(function (part) {
      var idx = part.indexOf('=')
      var key = idx >= 0 ? part.slice(0, idx) : part
      var value = idx >= 0 ? part.slice(idx + 1) : ''
      params[decodeURIComponent(key)] = decodeURIComponent(value)
    })
    if (params.edit) {
      showRoutes()
      openEditor(params.edit)
    } else if (params.detail) {
      showDetail(params.detail)
    } else {
      showRoutes()
    }
  }

  // ---------------------------------------------------------------- toast

  function toast(message, kind) {
    var root = $('#toast-root')
    if (!root) return
    var el = document.createElement('div')
    el.className = 'toast' + (kind === 'error' ? ' is-error' : '')
    el.textContent = message
    root.appendChild(el)
    window.setTimeout(function () {
      el.remove()
    }, 4200)
  }

  // ---------------------------------------------------------------- 事件

  document.addEventListener('click', function (event) {
    var target = event.target
    if (!target || !target.closest) return

    var section = target.closest('[data-section]')
    if (section && state.draft) {
      state.section = section.getAttribute('data-section')
      renderDrawerBody()
      return
    }

    var edit = target.closest('[data-edit]')
    if (edit) {
      openEditor(edit.getAttribute('data-edit'))
      return
    }

    var detail = target.closest('[data-detail]')
    if (detail) {
      showDetail(detail.getAttribute('data-detail'))
      return
    }

    if (target.closest('[data-act="back-routes"]')) {
      showRoutes()
      return
    }

    if (target.closest('[data-act="close-drawer"]')) {
      closeDrawer()
      return
    }

    if (target.closest('[data-act="close-add"]')) {
      closeAddModal()
      return
    }

    if (target.closest('[data-act="close-publish"]')) {
      closePublishModal()
      return
    }

    if (target.closest('#drawer-save')) {
      saveDraft()
      return
    }

    if (target.closest('#btn-publish')) {
      openPublishModal()
      return
    }

    if (target.closest('#publish-confirm')) {
      confirmPublish()
      return
    }

    if (target.closest('#btn-reload')) {
      state.rules = clone(MOCK.rules)
      state.baseRules = clone(MOCK.rules)
      state.dirty = false
      closeDrawer()
      $('#modal-root').innerHTML = ''
      history.replaceState(null, '', location.pathname + location.search)
      showRoutes()
      toast('已重置为初始模拟数据')
      return
    }

    if (target.closest('#btn-add-exclude') || target.closest('#btn-add-exclude-empty') || target.closest('[data-act="open-add"]')) {
      openAddModal()
      return
    }

    if (target.closest('#trial-run')) {
      runTrial()
      return
    }

    if (target.closest('#add-submit')) {
      submitAdd()
      return
    }

    var addTypeBtn = target.closest('[data-add-type]')
    if (addTypeBtn) {
      state.addType = addTypeBtn.getAttribute('data-add-type')
      $$('#add-type .seg').forEach(function (seg) {
        seg.classList.toggle('active', seg === addTypeBtn)
      })
      updateAddPreview()
      return
    }

    var addPresetEl = target.closest('[data-add-preset]')
    if (addPresetEl) {
      state.addValue = addPresetEl.getAttribute('data-add-preset')
      var input = $('#add-value')
      if (input) input.value = state.addValue
      state.addType = 'auto'
      $$('#add-type .seg').forEach(function (seg) {
        seg.classList.toggle('active', seg.getAttribute('data-add-type') === 'auto')
      })
      updateAddPreview()
      return
    }

    var preset = target.closest('[data-preset]')
    if (preset && state.draft) {
      addPreset(preset.getAttribute('data-preset'))
      return
    }

    var row = target.closest('.exclude-row')
    if (row) {
      var index = Number(row.getAttribute('data-index'))
      var act = target.closest('[data-act]')
      if (act) {
        var action = act.getAttribute('data-act')
        if (action === 'up') moveEntry(index, -1)
        else if (action === 'down') moveEntry(index, 1)
        else if (action === 'remove') removeEntry(index)
      }
    }
  })

  document.addEventListener('input', function (event) {
    var target = event.target
    if (!target) return
    if (target.classList && target.classList.contains('exclude-input') && state.draft) {
      var row = target.closest('.exclude-row')
      var auth = authOf(state.draft)
      var index = row ? Number(row.getAttribute('data-index')) : -1
      if (auth && auth.exclude_paths && auth.exclude_paths[index]) {
        auth.exclude_paths[index].value = target.value
        refreshAuthUI()
      }
      return
    }
    if (target.id === 'trial-path') {
      state.trialPath = target.value
      return
    }
    if (target.id === 'add-value') {
      state.addValue = target.value
      updateAddPreview()
      return
    }
    if (target.id === 'auth-client-id' && state.draft) {
      var auth0 = authOf(state.draft)
      if (auth0 && auth0.oauth2) auth0.oauth2.client_id = target.value
      return
    }
    if (target.id === 'auth-redirect-url' && state.draft) {
      var auth1 = authOf(state.draft)
      if (auth1 && auth1.oauth2) auth1.oauth2.redirect_url = target.value
      refreshAuthUI()
      return
    }
  })

  document.addEventListener('change', function (event) {
    var target = event.target
    if (!target) return
    if (target.classList && target.classList.contains('exclude-type') && state.draft) {
      var row = target.closest('.exclude-row')
      var auth = authOf(state.draft)
      var index = row ? Number(row.getAttribute('data-index')) : -1
      if (auth && auth.exclude_paths && auth.exclude_paths[index]) {
        auth.exclude_paths[index].matchType = target.value
        refreshAuthUI()
      }
      return
    }
    if (target.id === 'auth-type' && state.draft) {
      var auth2 = authOf(state.draft)
      if (auth2) {
        auth2.type = target.value
        if (auth2.type === 'oauth2' && !auth2.oauth2) {
          auth2.oauth2 = { provider: 'github', client_id: '' }
        }
      }
      renderDrawerBody()
      return
    }
    if (target.id === 'auth-enabled' && state.draft) {
      var auth3 = authOf(state.draft)
      if (auth3) auth3.enabled = target.checked
      refreshAuthUI()
      return
    }
    if (target.id === 'auth-provider' && state.draft) {
      var auth4 = authOf(state.draft)
      if (auth4 && auth4.oauth2) auth4.oauth2.provider = target.value
      return
    }
  })

  document.addEventListener('keydown', function (event) {
    if (event.key !== 'Escape') return
    if ($('#add-modal')) {
      closeAddModal()
      return
    }
    if ($('#publish-modal')) {
      closePublishModal()
      return
    }
    if ($('#rule-drawer')) closeDrawer()
  })

  function runTrial() {
    var input = $('#trial-path')
    var path = input ? input.value.trim() : state.trialPath
    if (!path) {
      toast('请输入要试算的请求路径', 'error')
      return
    }
    var auth = authOf(state.draft) || {}
    var result = U.evaluate(auth.exclude_paths || [], path)
    state.trialPath = path
    state.trial = { path: path, result: result }
    var box = $('#trial-result')
    if (box) box.innerHTML = trialResultHtml(state.trial)
  }

  window.addEventListener('hashchange', applyHash)

  applyHash()
})()
