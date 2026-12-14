import {
  FormField,
  FormInput,
  FormItem,
  FormSection,
  FormSelectField,
} from '../Form'
import type { BackendForm, StringKVForm } from '../../lib/configEntities'
import {
  HEADERS_REMOVE_PRESETS,
  applyPreset,
  validateHeadersRemove,
} from '../../lib/requestHeadersRemove'

/**
 * `request.headers_remove` editor: header NAMES only (no values) deleted right
 * before the upstream hop. Empty rows are ignored on save; errors are rendered
 * inline and block saving via `backendSaveDisabled`.
 */
function HeadersRemoveFields({
  rows,
  siblingHeaders,
  onChange,
}: {
  rows: string[]
  siblingHeaders: StringKVForm[]
  onChange: (rows: string[]) => void
}) {
  const list = Array.isArray(rows) ? rows : []
  const displayRows = list.length > 0 ? list : ['']
  const issues = validateHeadersRemove(
    displayRows,
    (siblingHeaders ?? []).map((row) => row.key),
  )
  const globalIssues = issues.filter((issue) => issue.index === undefined)
  const errorCount = issues.filter((issue) => issue.level === 'error').length

  const updateRow = (idx: number, value: string) => {
    onChange(displayRows.map((row, i) => (i === idx ? value : row)))
  }

  const removeRow = (idx: number) => {
    onChange(displayRows.filter((_, i) => i !== idx))
  }

  return (
    <FormItem
      label="删除请求头 request.headers_remove"
      hint="转发到上游前删除这些请求头（大小写不敏感）。作用在上游转发的最后一步，可删除 ingress 自动生成的 X-Forwarded-* / X-Real-IP。"
    >
      <div className="form-list-rows">
        {displayRows.map((name, idx) => {
          const rowIssues = issues.filter((issue) => issue.index === idx)
          const rowError = rowIssues.find((issue) => issue.level === 'error')
          const rowWarning = rowIssues.find((issue) => issue.level === 'warning')
          return (
            <div key={idx} className="form-list-row" style={{ alignItems: 'flex-start' }}>
              <div style={{ flex: 1, minWidth: 0 }}>
                <FormInput
                  placeholder="X-Forwarded-For"
                  value={name ?? ''}
                  aria-label={`headers_remove ${idx + 1}`}
                  aria-invalid={rowError ? true : undefined}
                  onChange={(e) => updateRow(idx, e.target.value)}
                />
                {rowError ? (
                  <p className="form-error-text" role="alert">
                    {rowError.message}
                  </p>
                ) : rowWarning ? (
                  <p className="form-hint">! {rowWarning.message}</p>
                ) : null}
              </div>
              <button
                type="button"
                className="btn btn-sm"
                aria-label={`删除删除请求头 ${idx + 1}`}
                onClick={() => removeRow(idx)}
              >
                ✕
              </button>
            </div>
          )
        })}
      </div>

      <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.5rem', alignItems: 'center', marginTop: '0.5rem' }}>
        <button
          type="button"
          className="btn btn-sm"
          onClick={() => onChange([...displayRows, ''])}
        >
          + 添加
        </button>
        <span className="form-hint" style={{ marginLeft: '0.25rem' }}>预设：</span>
        {HEADERS_REMOVE_PRESETS.map((preset) => (
          <button
            key={preset.id}
            type="button"
            className="btn btn-sm"
            title={preset.description}
            onClick={() => onChange(applyPreset(displayRows, preset))}
          >
            {preset.label}
          </button>
        ))}
      </div>
      <p className="form-hint" style={{ marginTop: '0.25rem' }}>
        全部转发头：删除 Forwarded / X-Forwarded-* / X-Real-IP / True-Client-IP；Cookie：不透传客户端
        Cookie；Accept-Encoding：让上游按未压缩内容返回。
      </p>

      {globalIssues.map((issue, index) => (
        <p
          key={index}
          className={issue.level === 'error' ? 'form-error-text' : 'form-hint'}
        >
          {issue.level === 'error' ? '✕' : '!'} {issue.message}
        </p>
      ))}
      {errorCount > 0 && (
        <p className="form-error-text" role="alert">
          发现 {errorCount} 个错误，修正后才能保存。
        </p>
      )}

      <details style={{ marginTop: '0.5rem' }}>
        <summary className="form-hint" style={{ cursor: 'pointer' }}>
          说明（生效顺序与上游实际看到的转发头）
        </summary>
        <div className="form-hint" style={{ marginTop: '0.25rem', lineHeight: 1.7 }}>
          <p style={{ margin: '0 0 0.25rem' }}>
            <strong>生效顺序</strong>
          </p>
          <ol style={{ margin: '0 0 0.5rem', paddingLeft: '1.25rem' }}>
            <li>ingress 先按 <code>request.headers</code> 设置 / 覆盖请求头；</li>
            <li>
              go-zoox/proxy 再合成 <code>X-Real-IP</code>、<code>X-Forwarded-Proto/Host/Port/Target</code>
              ，并按 <code>proxy.trust_proxy</code> 处理 <code>X-Forwarded-For</code>（信任模式只决定
              「生成」行为，不会清洗入站值，具体见下）；
            </li>
            <li>
              <strong>最后</strong>按本列表删除——所以本列表是能真正去掉这些头的唯一位置。
            </li>
          </ol>
          <p style={{ margin: '0 0 0.25rem' }}>
            <strong>上游实际看到的 XFF</strong>
          </p>
          <ul style={{ margin: '0 0 0.5rem', paddingLeft: '1.25rem' }}>
            <li>入站 XFF 首段是合法 IP（含重复头行）→ 原样透传，两种 trust_proxy 模式下都不追加；</li>
            <li>入站 XFF 首段不是合法 IP（如 <code>unknown</code>）→ 关闭时写为单个客户端 IP，开启时写为「原值, 客户端 IP」；</li>
            <li>入站只有 X-Real-IP / True-Client-IP 时 → 不会生成 X-Forwarded-For（完全没有该头）。</li>
          </ul>
          <p style={{ margin: '0 0 0.5rem' }}>
            所以 <code>trust_proxy</code> 不能用来「清洗」客户端伪造的 XFF；要「不透传客户端 XFF」，
            配置本列表删除 <code>X-Forwarded-For</code> / <code>X-Real-IP</code> / <code>True-Client-IP</code> 即可。
          </p>
          <p style={{ margin: '0 0 0.25rem' }}>
            <strong>做不到的事</strong>
          </p>
          <ul style={{ margin: 0, paddingLeft: '1.25rem' }}>
            <li>
              出站仍会有 <code>X-Forwarded-Proto/Host/Port/Target</code>
              （真实值，用于上游构造链接），除非一并删除；
            </li>
            <li>未配置时<strong>不会</strong>清掉入站的其他自定义头（原样透传）；</li>
            <li>
              不能删除请求行 / <code>Host</code> 本身（Host 请用 <code>request.host.rewrite</code> 改写）。
            </li>
          </ul>
        </div>
      </details>
    </FormItem>
  )
}

function KVListFields({
  label,
  hint,
  rows,
  onChange,
}: {
  label: string
  hint?: string
  rows: StringKVForm[]
  onChange: (rows: StringKVForm[]) => void
}) {
  const updateRow = (idx: number, field: 'key' | 'value', value: string) => {
    const next = rows.map((row, i) => (i === idx ? { ...row, [field]: value } : row))
    onChange(next)
  }

  const removeRow = (idx: number) => {
    const next = rows.filter((_, i) => i !== idx)
    onChange(next.length > 0 ? next : [{ key: '', value: '' }])
  }

  return (
    <FormItem label={label} hint={hint}>
      {rows.length > 0 && (
        <div className="form-list-rows">
          {rows.map((row, idx) => (
            <div key={idx} className="form-list-row">
              <FormInput
                placeholder="键名"
                value={row.key}
                aria-label={`${label} key ${idx + 1}`}
                onChange={(e) => updateRow(idx, 'key', e.target.value)}
              />
              <FormInput
                placeholder="值"
                value={row.value}
                aria-label={`${label} value ${idx + 1}`}
                onChange={(e) => updateRow(idx, 'value', e.target.value)}
              />
              <button
                type="button"
                className="btn btn-sm"
                aria-label={`删除 ${label} ${idx + 1}`}
                onClick={() => removeRow(idx)}
              >
                ✕
              </button>
            </div>
          ))}
        </div>
      )}
      <button
        type="button"
        className="btn btn-sm"
        style={{ marginTop: rows.length > 0 ? '0.5rem' : 0 }}
        onClick={() => onChange([...rows, { key: '', value: '' }])}
      >
        + 添加
      </button>
    </FormItem>
  )
}

export function ServiceRequestFormFields<T extends BackendForm>({
  form,
  onChange,
  idPrefix = '',
  embedded = false,
  showStripPrefixHint = false,
}: {
  form: T
  onChange: (next: T) => void
  idPrefix?: string
  embedded?: boolean
  /** Path-level editor: warn when strip_prefix conflicts with path rewrites. */
  showStripPrefixHint?: boolean
}) {
  const patch = (fn: (next: T) => void) => {
    const next = { ...form }
    fn(next)
    onChange(next)
  }

  const pathRewrites = form.service_request_path_rewrites
  const stripPrefixConflict =
    showStripPrefixHint &&
    form.service_strip_prefix &&
    pathRewrites.some((r) => r.trim())

  const updatePathRewrite = (idx: number, value: string) => {
    patch((n) => {
      const next = [...n.service_request_path_rewrites]
      next[idx] = value
      n.service_request_path_rewrites = next
    })
  }

  const removePathRewrite = (idx: number) => {
    patch((n) => {
      n.service_request_path_rewrites = n.service_request_path_rewrites.filter((_, i) => i !== idx)
    })
  }

  return (
    <>
      <FormSection title={embedded ? undefined : '上游请求 service.request'}>
        <FormSelectField
          label="Host 改写 request.host.rewrite"
          keyName={`${idPrefix}service.request.host.rewrite`}
          hint="默认跟随 service.mode；external 通常等价于改写为上游 Host"
          value={form.service_request_host_rewrite}
          onChange={(e) => patch((n) => {
            n.service_request_host_rewrite = e.target.value as BackendForm['service_request_host_rewrite']
          })}
        >
          <option value="default">默认（跟随 mode）</option>
          <option value="true">强制改写 Host</option>
          <option value="false">不改写 Host</option>
        </FormSelectField>

        <FormItem
          label="路径改写 request.path.rewrites"
          hint="格式 ^/prefix/(.*):/$1；与 strip_prefix 不可同时配置"
        >
          {stripPrefixConflict && (
            <p className="form-hint form-hint--warn" style={{ marginBottom: '0.5rem' }}>
              已启用 strip_prefix，请关闭 strip_prefix 或清空路径改写规则后再保存。
            </p>
          )}
          {pathRewrites.length > 0 && (
            <div className="form-list-rows">
              {pathRewrites.map((rule, idx) => (
                <div key={idx} className="form-list-row">
                  <FormInput
                    placeholder="^/api/v1/(.*):/api/v2/$1"
                    value={rule}
                    aria-label={`path rewrite ${idx + 1}`}
                    onChange={(e) => updatePathRewrite(idx, e.target.value)}
                  />
                  <button
                    type="button"
                    className="btn btn-sm"
                    aria-label={`删除路径改写 ${idx + 1}`}
                    onClick={() => removePathRewrite(idx)}
                  >
                    ✕
                  </button>
                </div>
              ))}
            </div>
          )}
          <button
            type="button"
            className="btn btn-sm"
            style={{ marginTop: pathRewrites.length > 0 ? '0.5rem' : 0 }}
            onClick={() => patch((n) => {
              n.service_request_path_rewrites = [...n.service_request_path_rewrites, '']
            })}
          >
            + 添加路径规则
          </button>
        </FormItem>

        <KVListFields
          label="请求头 request.headers"
          hint="转发到上游时附加或覆盖的请求头"
          rows={form.service_request_headers}
          onChange={(rows) => patch((n) => { n.service_request_headers = rows })}
        />

        <HeadersRemoveFields
          rows={form.service_request_headers_remove}
          siblingHeaders={form.service_request_headers}
          onChange={(rows) => patch((n) => { n.service_request_headers_remove = rows })}
        />

        <KVListFields
          label="查询参数 request.query"
          hint="转发到上游时附加或覆盖的 query 参数"
          rows={form.service_request_query}
          onChange={(rows) => patch((n) => { n.service_request_query = rows })}
        />

        <FormField
          label="转发延迟 request.delay（毫秒）"
          keyName={`${idPrefix}service.request.delay`}
          type="number"
          hint="发送上游请求前的延迟；0 表示不设置"
          value={form.service_request_delay || ''}
          onChange={(e) => patch((n) => {
            n.service_request_delay = Number(e.target.value) || 0
          })}
        />

        <FormField
          label="上游超时 request.timeout（秒）"
          keyName={`${idPrefix}service.request.timeout`}
          type="number"
          hint="上游请求超时；0 表示使用框架默认"
          value={form.service_request_timeout || ''}
          onChange={(e) => patch((n) => {
            n.service_request_timeout = Number(e.target.value) || 0
          })}
        />
      </FormSection>

      <FormSection title={embedded ? undefined : '上游响应 service.response'}>
        <KVListFields
          label="响应头 response.headers"
          hint="由 ingress 写入客户端响应的额外头（与安全模块独立）"
          rows={form.service_response_headers}
          onChange={(rows) => patch((n) => { n.service_response_headers = rows })}
        />
      </FormSection>
    </>
  )
}
