/**
 * 纯逻辑冒烟：node scripts/smoke.js
 * 覆盖 auto 推断、编译/匹配、顺序命中、回调冲突校验与 YAML 序列化。
 */
'use strict'

const assert = require('node:assert/strict')
const U = require('../js/exclude-utils.js')

// --- auto 推断 -----------------------------------------------------------
assert.equal(U.inferMatchType('/healthz'), 'exact')
assert.equal(U.inferMatchType('/favicon.ico'), 'exact')
assert.equal(U.inferMatchType('/assets/'), 'prefix')
assert.equal(U.inferMatchType('/static/*'), 'prefix')
assert.equal(U.inferMatchType('^/api/v1/webhook/.*$'), 'regex')
assert.equal(U.inferMatchType('/assets/(css|js)/'), 'regex')
assert.equal(U.inferMatchType(''), 'exact')

// 显式 match_type 覆盖推断
assert.equal(U.effectiveMatchType({ value: '/assets/', matchType: 'exact' }), 'exact')
assert.equal(U.effectiveMatchType({ value: '/assets/', matchType: 'prefix' }), 'prefix')
assert.equal(U.effectiveMatchType({ value: '/assets/' }), 'prefix')

// --- 编译 / 匹配 ---------------------------------------------------------
const exact = U.compileEntry({ value: '/healthz' })
assert.equal(exact.ok, true)
assert.equal(exact.type, 'exact')
assert.equal(U.matches(exact, '/healthz'), true)
assert.equal(U.matches(exact, '/healthz/extra'), false)

const prefix = U.compileEntry({ value: '/static/*' })
assert.equal(prefix.type, 'prefix')
assert.equal(prefix.prefix, '/static/')
assert.equal(U.matches(prefix, '/static/app.js'), true)
assert.equal(U.matches(prefix, '/static2/app.js'), false)

const regex = U.compileEntry({ value: '^/api/v1/webhook/.*$' })
assert.equal(regex.type, 'regex')
assert.equal(U.matches(regex, '/api/v1/webhook/github'), true)
assert.equal(U.matches(regex, '/api/v1/orders'), false)

// 非法规则
assert.equal(U.compileEntry({ value: '^(/assets/' }).ok, false)
assert.match(U.compileEntry({ value: '^(/assets/' }).error, /正则/)
assert.equal(U.compileEntry({ value: '/a/../b' }).ok, false)
assert.equal(U.compileEntry({ value: '//double' }).ok, false)
assert.equal(U.compileEntry({ value: '/%2e%2e/etc' }).ok, false)
assert.equal(U.compileEntry({ value: 'assets/' }).ok, false)

// --- 列表顺序：首条命中生效 ----------------------------------------------
const entries = [
  { value: '/assets/', matchType: 'auto' },
  { value: '/assets/css/', matchType: 'auto' },
  { value: '/healthz', matchType: 'auto' },
]
const hit = U.evaluate(entries, '/assets/css/app.css')
assert.equal(hit.status, 'excluded')
assert.equal(hit.index, 0) // 先匹配到更宽的 /assets/
assert.equal(U.evaluate(entries, '/healthz').index, 2)
assert.equal(U.evaluate(entries, '/v2/orders').status, 'required')

// --- 回调路径 -----------------------------------------------------------
assert.deepEqual(U.oauth2CallbackPaths({ type: 'oauth2' }), ['/oauth2/callback'])
assert.deepEqual(
  U.oauth2CallbackPaths({ type: 'oauth2', oauth2: { redirect_url: 'https://api.example.com/oauth2/callback?x=1' } }),
  ['/oauth2/callback'],
)
assert.deepEqual(
  U.oauth2CallbackPaths({ type: 'oauth2', oauth2: { redirect_url: 'https://api.example.com/sso/cb' } }),
  ['/sso/cb'],
)
assert.deepEqual(
  U.oauth2CallbackPaths({ type: 'oauth2', oauth2: { redirect_url: '/relative/cb?x=1' } }),
  ['/relative/cb'],
)

// --- 校验：回调冲突 / 全匹配 / 重复 --------------------------------------
const ctx = { authType: 'oauth2', callbackPaths: ['/oauth2/callback'] }
const callbackResult = U.validateEntries([{ value: '/oauth2/callback', matchType: 'auto' }], ctx)[0]
assert.ok(callbackResult.issues.some((issue) => issue.code === 'oauth2_callback' && issue.level === 'error'))

const broadPrefix = U.validateEntries([{ value: '/', matchType: 'prefix' }], ctx)[0]
assert.ok(broadPrefix.issues.some((issue) => issue.code === 'match_all'))
assert.ok(broadPrefix.issues.some((issue) => issue.code === 'oauth2_callback'))

const broadRegex = U.validateEntries([{ value: '^/.*$', matchType: 'regex' }], ctx)[0]
assert.ok(broadRegex.issues.some((issue) => issue.code === 'match_all'))

const dup = U.validateEntries(
  [
    { value: '/assets/', matchType: 'auto' },
    { value: '/assets/', matchType: 'prefix' },
  ],
  ctx,
)
assert.ok(dup[1].issues.some((issue) => issue.code === 'duplicate' && issue.level === 'warn'))

// 非 OAuth2 不检查回调（ctx.callbackPaths 为空）
const basicCtx = { authType: 'basic', callbackPaths: [] }
assert.equal(
  U.validateEntries([{ value: '/oauth2/callback', matchType: 'auto' }], basicCtx)[0].issues.length,
  0,
)

// 合法列表无 error
const clean = U.validateEntries(
  [
    { value: '/healthz', matchType: 'auto' },
    { value: '/assets/', matchType: 'auto' },
    { value: '^/api/v1/webhook/.*$', matchType: 'auto' },
  ],
  ctx,
)
assert.equal(U.hasErrors(clean), false)
assert.equal(U.countIssues(clean, 'error'), 0)

// --- YAML 序列化 ---------------------------------------------------------
const yaml = U.buildAuthYAML({
  type: 'oauth2',
  oauth2: { provider: 'github', client_id: 'Iv1.9f2c' },
  exclude_paths: [
    { value: '/healthz', matchType: 'auto' },
    { value: '/assets/', matchType: 'auto' },
    { value: '^/api/v1/webhook/.*$', matchType: 'regex' },
  ],
})
assert.match(yaml, /auth:\n {2}type: oauth2/)
assert.match(yaml, /oauth2:\n {4}provider: github/)
assert.match(yaml, /exclude_paths:/)
assert.match(yaml, /- \/healthz {3}# 自动 → 精确/)
assert.match(yaml, /- \/assets\/ {3}# 自动 → 前缀/)
assert.match(yaml, /- match: \^\/api\/v1\/webhook\/.\*\$/)
assert.match(yaml, /match_type: regex/)

const emptyYaml = U.buildAuthYAML({ type: 'oauth2', exclude_paths: [] })
assert.match(emptyYaml, /exclude_paths:\n {4}\[\]/)

console.log('all logic checks passed')
