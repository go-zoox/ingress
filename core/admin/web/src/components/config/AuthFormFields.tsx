import { useState } from 'react'
import {
  FormCheckbox,
  FormField,
  FormSection,
  FormSelectField,
} from '../Form'
import { authExcludeFormContext, type BackendForm } from '../../lib/configEntities'
import {
  AUTH_EXCLUDE_MATCH_TYPES,
  AUTH_EXCLUDE_TYPE_LABELS,
  autoInferenceLabel,
  buildAuthYAML,
  evaluateEntries,
  isCanonicalPath,
  validateEntries,
  type AuthExcludeEvaluation,
  type AuthExcludePathForm,
} from '../../lib/authExcludePaths'

const OAUTH2_PROVIDERS = [
  { value: '', label: '选择 Provider...' },
  { value: 'github', label: 'GitHub' },
  { value: 'gitlab', label: 'GitLab' },
  { value: 'google', label: 'Google' },
  { value: 'microsoft', label: 'Microsoft' },
  { value: 'feishu', label: '飞书 (Feishu)' },
  { value: 'slack', label: 'Slack' },
  { value: 'kakao', label: 'Kakao' },
  { value: 'doreamon', label: 'Doreamon' },
  { value: 'auth0', label: 'Auth0' },
  { value: 'okta', label: 'Okta' },
]

const OAUTH2_BASE_URL_PROVIDERS = ['doreamon', 'auth0', 'okta']

const AUTH_EXCLUDE_PRESETS = [
  '/healthz',
  '/readyz',
  '/favicon.ico',
  '/assets/',
  '/static/*',
  '^/api/v1/webhook/.*$',
]

export function AuthFormFields<T extends BackendForm>({
  form,
  onChange,
  idPrefix = '',
  embedded = false,
}: {
  form: T
  onChange: (next: T) => void
  idPrefix?: string
  embedded?: boolean
}) {
  const patch = (fn: (next: T) => void) => {
    const next = { ...form }
    fn(next)
    onChange(next)
  }

  return (
    <FormSection title={embedded ? undefined : '认证 backend.service.auth'}>
      <FormSelectField
        label="认证类型"
        keyName={`${idPrefix}service.auth.type`}
        value={form.auth_type}
        onChange={(e) => {
          const val = e.target.value as BackendForm['auth_type']
          patch((n) => {
            n.auth_type = val
            // Reset enabled to undefined when switching type
            n.auth_enabled = undefined
            // Reset when switching type
            if (val === 'basic' && n.auth_basic_users.length === 0) {
              n.auth_basic_users = [{ username: '', password: '' }]
            }
          })
        }}
      >
        <option value="">无认证</option>
        <option value="basic">Basic Auth</option>
        <option value="bearer">Bearer Token</option>
        <option value="oauth2">OAuth2</option>
        <option value="jwt">JWT</option>
        <option value="oidc">OIDC</option>
      </FormSelectField>

      {form.auth_type !== '' && (
        <FormCheckbox
          label="启用认证 auth.enabled（取消勾选可临时禁用，保留配置）"
          checked={form.auth_enabled !== false}
          onChange={(v) => patch((n) => { n.auth_enabled = v ? undefined : false })}
        />
      )}

      {form.auth_type === 'basic' && (
        <>
          {form.auth_basic_users.map((user, idx) => (
            <div key={idx} style={{ display: 'flex', gap: '0.5rem', alignItems: 'flex-end' }}>
              <FormField
                label={idx === 0 ? '用户名' : ''}
                keyName={`${idPrefix}service.auth.basic.users[${idx}].username`}
                value={user.username}
                onChange={(e) => {
                  const users = [...form.auth_basic_users]
                  users[idx] = { ...users[idx], username: e.target.value }
                  patch((n) => { n.auth_basic_users = users })
                }}
              />
              <FormField
                label={idx === 0 ? '密码' : ''}
                keyName={`${idPrefix}service.auth.basic.users[${idx}].password`}
                type="password"
                value={user.password}
                onChange={(e) => {
                  const users = [...form.auth_basic_users]
                  users[idx] = { ...users[idx], password: e.target.value }
                  patch((n) => { n.auth_basic_users = users })
                }}
              />
              {form.auth_basic_users.length > 1 && (
                <button type="button" className="btn btn-sm" onClick={() => {
                  const users = form.auth_basic_users.filter((_, i) => i !== idx)
                  patch((n) => { n.auth_basic_users = users })
                }}>✕</button>
              )}
            </div>
          ))}
          <button type="button" className="btn btn-sm" onClick={() => {
            patch((n) => { n.auth_basic_users = [...n.auth_basic_users, { username: '', password: '' }] })
          }}>+ 添加用户</button>
        </>
      )}

      {form.auth_type === 'bearer' && (
        <FormField
          label="Tokens（逗号分隔）"
          keyName={`${idPrefix}service.auth.bearer.tokens`}
          hint="多个 token 用英文逗号分隔"
          value={form.auth_bearer_tokens}
          onChange={(e) => patch((n) => { n.auth_bearer_tokens = e.target.value })}
        />
      )}

      {form.auth_type === 'oauth2' && (
        <>
          <FormSelectField
            label="OAuth2 Provider"
            keyName={`${idPrefix}service.auth.oauth2.provider`}
            value={form.auth_oauth2_provider}
            onChange={(e) => patch((n) => { n.auth_oauth2_provider = e.target.value })}
          >
            {OAUTH2_PROVIDERS.map(p => (
              <option key={p.value} value={p.value}>{p.label}</option>
            ))}
          </FormSelectField>
          <FormField
            label="Client ID"
            keyName={`${idPrefix}service.auth.oauth2.client_id`}
            value={form.auth_oauth2_client_id}
            onChange={(e) => patch((n) => { n.auth_oauth2_client_id = e.target.value })}
          />
          <FormField
            label="Client Secret"
            keyName={`${idPrefix}service.auth.oauth2.client_secret`}
            type="password"
            value={form.auth_oauth2_client_secret}
            onChange={(e) => patch((n) => { n.auth_oauth2_client_secret = e.target.value })}
          />
          <FormField
            label="Redirect URL（可选，留空自动生成）"
            keyName={`${idPrefix}service.auth.oauth2.redirect_url`}
            hint="留空时根据请求 Host 自动生成 /oauth2/callback"
            value={form.auth_oauth2_redirect_url}
            onChange={(e) => patch((n) => { n.auth_oauth2_redirect_url = e.target.value })}
          />
          {OAUTH2_BASE_URL_PROVIDERS.includes(form.auth_oauth2_provider) && (
            <FormField
              label={form.auth_oauth2_provider === 'doreamon'
                ? '登录基地址（可选，留空使用 login.zcorky.com）'
                : '租户基地址（必填，例如 https://acme.auth0.com）'}
              keyName={`${idPrefix}service.auth.oauth2.base_url`}
              hint={form.auth_oauth2_provider === 'doreamon'
                ? '私有化部署的哆啦A梦登录站，仅 doreamon 生效'
                : 'auth0 / okta 的租户域名，登录与换取 token 都走这个地址'}
              placeholder={form.auth_oauth2_provider === 'doreamon' ? 'https://login.zcorky.com' : 'https://acme.auth0.com'}
              value={form.auth_oauth2_base_url}
              onChange={(e) => patch((n) => { n.auth_oauth2_base_url = e.target.value })}
            />
          )}
          <FormField
            label="Scopes（可选，逗号分隔）"
            keyName={`${idPrefix}service.auth.oauth2.scopes`}
            hint="留空使用 Provider 默认 scopes"
            value={form.auth_oauth2_scopes}
            onChange={(e) => patch((n) => { n.auth_oauth2_scopes = e.target.value })}
          />

          <FormCheckbox
            label="启用 Connect JWT Headers（向上游注入用户信息）"
            checked={form.auth_oauth2_connect_enabled}
            onChange={(v) => patch((n) => { n.auth_oauth2_connect_enabled = v })}
          />

          {form.auth_oauth2_connect_enabled && (
            <>
              <FormField
                label="JWT Secret"
                keyName={`${idPrefix}service.auth.oauth2.connect.jwt.secret`}
                type="password"
                value={form.auth_oauth2_connect_jwt_secret}
                onChange={(e) => patch((n) => { n.auth_oauth2_connect_jwt_secret = e.target.value })}
              />
              <FormSelectField
                label="JWT Algorithm"
                keyName={`${idPrefix}service.auth.oauth2.connect.jwt.algorithm`}
                value={form.auth_oauth2_connect_jwt_algorithm}
                onChange={(e) => patch((n) => { n.auth_oauth2_connect_jwt_algorithm = e.target.value })}
              >
                <option value="hs256">HS256</option>
                <option value="hs384">HS384</option>
                <option value="hs512">HS512</option>
              </FormSelectField>
              <FormField
                label="JWT Expires In"
                keyName={`${idPrefix}service.auth.oauth2.connect.jwt.expires_in`}
                hint="默认 5m（5分钟）"
                value={form.auth_oauth2_connect_jwt_expires_in}
                onChange={(e) => patch((n) => { n.auth_oauth2_connect_jwt_expires_in = e.target.value })}
              />
            </>
          )}
        </>
      )}

      {form.auth_type === 'jwt' && (
        <>
          <FormField
            label="JWT Secret（HS256/384/512）"
            keyName={`${idPrefix}service.auth.jwt.secret`}
            type="password"
            hint="对称密钥；也可写在 auth.secret（旧写法）"
            value={form.auth_jwt_secret}
            onChange={(e) => patch((n) => { n.auth_jwt_secret = e.target.value })}
          />
          <FormField
            label="Public Key PEM（RS*/ES*，可选）"
            keyName={`${idPrefix}service.auth.jwt.public_key`}
            hint="非对称验签时使用"
            value={form.auth_jwt_public_key}
            onChange={(e) => patch((n) => { n.auth_jwt_public_key = e.target.value })}
          />
          <FormSelectField
            label="Algorithm"
            keyName={`${idPrefix}service.auth.jwt.algorithm`}
            value={form.auth_jwt_algorithm}
            onChange={(e) => patch((n) => { n.auth_jwt_algorithm = e.target.value })}
          >
            <option value="HS256">HS256</option>
            <option value="HS384">HS384</option>
            <option value="HS512">HS512</option>
          </FormSelectField>
          <FormField
            label="Issuer（可选）"
            keyName={`${idPrefix}service.auth.jwt.issuer`}
            value={form.auth_jwt_issuer}
            onChange={(e) => patch((n) => { n.auth_jwt_issuer = e.target.value })}
          />
          <FormField
            label="Audience（可选）"
            keyName={`${idPrefix}service.auth.jwt.audience`}
            value={form.auth_jwt_audience}
            onChange={(e) => patch((n) => { n.auth_jwt_audience = e.target.value })}
          />
          <p className="form-hint">客户端在 Authorization: Bearer &lt;token&gt; 中携带 JWT。</p>
        </>
      )}

      {form.auth_type === 'oidc' && (
        <>
          <p className="form-hint">
            配置 <strong>Provider</strong> 启用浏览器重定向登录；配置 <strong>Issuer</strong> 启用 Bearer Token（JWKS）校验 API。
          </p>
          <FormSelectField
            label="OIDC Provider（会话模式）"
            keyName={`${idPrefix}service.auth.oidc.provider`}
            value={form.auth_oidc_provider}
            onChange={(e) => patch((n) => { n.auth_oidc_provider = e.target.value })}
          >
            {OAUTH2_PROVIDERS.map(p => (
              <option key={p.value || 'none'} value={p.value}>{p.label}</option>
            ))}
          </FormSelectField>
          {form.auth_oidc_provider && (
            <>
              <FormField
                label="Client ID"
                keyName={`${idPrefix}service.auth.oidc.client_id`}
                value={form.auth_oidc_client_id}
                onChange={(e) => patch((n) => { n.auth_oidc_client_id = e.target.value })}
              />
              <FormField
                label="Client Secret"
                keyName={`${idPrefix}service.auth.oidc.client_secret`}
                type="password"
                value={form.auth_oidc_client_secret}
                onChange={(e) => patch((n) => { n.auth_oidc_client_secret = e.target.value })}
              />
              <FormField
                label="Redirect URL（可选）"
                keyName={`${idPrefix}service.auth.oidc.redirect_url`}
                value={form.auth_oidc_redirect_url}
                onChange={(e) => patch((n) => { n.auth_oidc_redirect_url = e.target.value })}
              />
              <FormField
                label="Scopes（可选，逗号分隔）"
                keyName={`${idPrefix}service.auth.oidc.scopes`}
                hint="未填时自动包含 openid"
                value={form.auth_oidc_scopes}
                onChange={(e) => patch((n) => { n.auth_oidc_scopes = e.target.value })}
              />
            </>
          )}
          <FormField
            label="Issuer URL（Bearer 模式）"
            keyName={`${idPrefix}service.auth.oidc.issuer`}
            hint="如 https://accounts.example.com — 通过 OIDC Discovery + JWKS 验签"
            value={form.auth_oidc_issuer}
            onChange={(e) => patch((n) => { n.auth_oidc_issuer = e.target.value })}
          />
          <FormField
            label="Audience（Bearer 模式，可选）"
            keyName={`${idPrefix}service.auth.oidc.audience`}
            value={form.auth_oidc_audience}
            onChange={(e) => patch((n) => { n.auth_oidc_audience = e.target.value })}
          />
        </>
      )}

      {form.auth_type !== '' && (
        <AuthExcludePathsEditor
          entries={form.auth_exclude_paths}
          authEnabled={authExcludeFormContext(form).authEnabled}
          callbackPaths={authExcludeFormContext(form).callbackPaths}
          idPrefix={idPrefix}
          onChange={(entries) => patch((n) => { n.auth_exclude_paths = entries })}
        />
      )}
    </FormSection>
  )
}

const authExcludeRowStyle = {
  display: 'flex',
  gap: '0.5rem',
  alignItems: 'flex-end',
  marginBottom: '0.25rem',
} as const

/**
 * Editor for `backend.service.auth.exclude_paths`.
 *
 * Semantics mirror the Go side: ordered first-match wins, auto inference,
 * non-canonical request paths fail closed. Error-level issues block saving via
 * `backendSaveDisabled` / `ruleSaveDisabled` in `lib/configEntities.ts`.
 */
function AuthExcludePathsEditor({
  entries,
  authEnabled,
  callbackPaths,
  idPrefix,
  onChange,
}: {
  entries: AuthExcludePathForm[]
  authEnabled: boolean
  callbackPaths: string[]
  idPrefix: string
  onChange: (entries: AuthExcludePathForm[]) => void
}) {
  const [trialPath, setTrialPath] = useState('')
  const [trialResult, setTrialResult] = useState<AuthExcludeEvaluation | null>(null)

  const list = Array.isArray(entries) ? entries : []
  const validation = validateEntries(list, { authEnabled, callbackPaths })
  const globalIssues = validation.issues.filter((issue) => issue.index === undefined)

  const update = (next: AuthExcludePathForm[]) => {
    setTrialResult(null)
    onChange(next)
  }

  const updateEntry = (index: number, patch: Partial<AuthExcludePathForm>) => {
    const next = list.map((entry, i) => (i === index ? { ...entry, ...patch } : entry))
    update(next)
  }

  const moveEntry = (index: number, delta: number) => {
    const target = index + delta
    if (target < 0 || target >= list.length) return
    const next = [...list]
    const tmp = next[index]
    next[index] = next[target]
    next[target] = tmp
    update(next)
  }

  const addEntry = (match = '') => update([...list, { match, match_type: 'auto' }])

  const addPreset = (match: string) => {
    if (list.some((entry) => entry.match.trim() === match)) return
    addEntry(match)
  }

  const trial = () => {
    setTrialResult(evaluateEntries(list, trialPath))
  }

  return (
    <FormSection title="免认证路径 auth.exclude_paths">
      <p className="form-hint">
        只跳过认证阶段；WAF / 限流 / 维护模式仍会执行。按顺序匹配，首条命中生效，只匹配请求 path（不含 query，大小写敏感）。
      </p>

      {list.length === 0 && (
        <p className="form-hint">暂无免认证路径。可直接添加，或使用下方常用预设。</p>
      )}

      {list.map((entry, index) => {
        const rowIssues = validation.results.find((result) => result.index === index)?.issues ?? []
        return (
          <div key={index}>
            <div style={authExcludeRowStyle}>
              <span className="form-hint" style={{ minWidth: '1.25rem', textAlign: 'right' }}>
                {index + 1}
              </span>
              <div style={{ flex: '1 1 0', minWidth: 0 }}>
                <FormField
                  label={index === 0 ? '路径（match）' : ''}
                  keyName={`${idPrefix}service.auth.exclude_paths[${index}].match`}
                  placeholder="/healthz 或 ^/api/v1/webhook/.*$"
                  value={entry.match}
                  onChange={(e) => updateEntry(index, { match: e.target.value })}
                />
              </div>
              <div style={{ width: '8.5rem' }}>
                <FormSelectField
                  label={index === 0 ? '匹配方式' : ''}
                  keyName={`${idPrefix}service.auth.exclude_paths[${index}].match_type`}
                  value={entry.match_type}
                  onChange={(e) => {
                    updateEntry(index, {
                      match_type: e.target.value as AuthExcludePathForm['match_type'],
                    })
                  }}
                >
                  {AUTH_EXCLUDE_MATCH_TYPES.map((type) => (
                    <option key={type} value={type}>{AUTH_EXCLUDE_TYPE_LABELS[type]}</option>
                  ))}
                </FormSelectField>
              </div>
              <div style={{ display: 'flex', gap: '0.25rem', alignItems: 'center', paddingBottom: '0.4rem' }}>
                {entry.match_type === 'auto' && entry.match.trim() !== '' && (
                  <span className="badge" title="auto 推断出的实际匹配方式">
                    {autoInferenceLabel(entry)}
                  </span>
                )}
                <button
                  type="button"
                  className="btn btn-sm"
                  title="上移"
                  disabled={index === 0}
                  onClick={() => moveEntry(index, -1)}
                >↑</button>
                <button
                  type="button"
                  className="btn btn-sm"
                  title="下移"
                  disabled={index === list.length - 1}
                  onClick={() => moveEntry(index, 1)}
                >↓</button>
                <button
                  type="button"
                  className="btn btn-sm"
                  title="删除"
                  onClick={() => update(list.filter((_, i) => i !== index))}
                >✕</button>
              </div>
            </div>
            {rowIssues.map((issue, issueIndex) => (
              <p
                key={issueIndex}
                className={issue.level === 'error' ? 'form-hint form-hint-warn' : 'form-hint'}
                style={{ marginLeft: '1.75rem' }}
              >
                {issue.level === 'error' ? '✕' : '!'} {issue.message}
              </p>
            ))}
          </div>
        )
      })}

      <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center', flexWrap: 'wrap', marginTop: '0.25rem' }}>
        <button type="button" className="btn btn-sm" onClick={() => addEntry()}>+ 添加路径</button>
        <span className="form-hint">常用预设：</span>
        {AUTH_EXCLUDE_PRESETS.map((preset) => (
          <button
            key={preset}
            type="button"
            className="btn btn-sm"
            title={`添加 ${preset}`}
            onClick={() => addPreset(preset)}
          >{preset}</button>
        ))}
      </div>

      {(validation.errors.length > 0 || validation.warnings.length > 0) && (
        <div style={{ marginTop: '0.5rem' }}>
          {validation.errors.length > 0 && (
            <p className="form-hint form-hint-warn">
              ✕ {validation.errors.length} 个错误（修正后才能保存）
            </p>
          )}
          {validation.warnings.length > 0 && (
            <p className="form-hint">! {validation.warnings.length} 个警告</p>
          )}
          {globalIssues.map((issue, index) => (
            <p
              key={index}
              className={issue.level === 'error' ? 'form-hint form-hint-warn' : 'form-hint'}
            >
              {issue.level === 'error' ? '✕' : '!'} {issue.message}
            </p>
          ))}
        </div>
      )}
      {validation.issues.length === 0 && list.length > 0 && (
        <p className="form-hint">✓ 校验通过：{list.length} 条路径</p>
      )}

      <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'flex-end', marginTop: '0.5rem' }}>
        <div style={{ flex: '1 1 0', minWidth: 0 }}>
          <FormField
            label="认证试算（输入请求 path）"
            keyName={`${idPrefix}service.auth.exclude_paths.__trial`}
            placeholder="/healthz"
            value={trialPath}
            onChange={(e) => {
              setTrialPath(e.target.value)
              setTrialResult(null)
            }}
          />
        </div>
        <button type="button" className="btn btn-sm" onClick={trial}>试算</button>
      </div>
      {trialResult && (
        <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center', flexWrap: 'wrap' }}>
          {trialResult.status === 'excluded' ? (
            <>
              <span className="badge badge-block">免认证</span>
              <span className="form-hint">
                命中第 {trialResult.index + 1} 条：<code>{list[trialResult.index]?.match}</code>
              </span>
            </>
          ) : (
            <>
              <span className="badge badge-audit">需认证</span>
              <span className="form-hint">
                {trialPath.trim() !== '' && !isCanonicalPath(trialPath.trim())
                  ? '非规范 path（//、. ..、反斜杠、%2e 等），服务端按需认证处理'
                  : '未命中任何免认证路径'}
              </span>
            </>
          )}
        </div>
      )}

      <details style={{ marginTop: '0.5rem' }}>
        <summary className="form-hint" style={{ cursor: 'pointer' }}>
          预览将写入 ingress.yaml 的 auth.exclude_paths 片段
        </summary>
        <pre
          className="form-hint"
          style={{ whiteSpace: 'pre-wrap', margin: '0.25rem 0 0', padding: '0.5rem', border: '1px solid rgba(127,127,127,0.25)', borderRadius: '4px' }}
        >{buildAuthYAML({ exclude_paths: list })}</pre>
      </details>
    </FormSection>
  )
}
