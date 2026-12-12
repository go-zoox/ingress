import type { CSSProperties } from 'react'
import {
  FormCheckbox,
  FormField,
  FormGrid,
  FormItem,
  FormSection,
  FormSelectField,
  FormTextareaField,
} from '../Form'
import {
  COMPRESSION_ALGORITHMS,
  COMPRESSION_ALGORITHM_LABELS,
  COMPRESSION_EXCLUDE_MATCH_TYPES,
  COMPRESSION_EXCLUDE_TYPE_LABELS,
  COMPRESSION_LEVEL_RANGES,
  COMPRESSION_UPSTREAM_MODES,
  COMPRESSION_UPSTREAM_MODE_LABELS,
  DEFAULT_COMPRESSION_ALGORITHMS,
  DEFAULT_COMPRESSION_LEVELS,
  DEFAULT_COMPRESSION_MIN_SIZE,
  DEFAULT_COMPRESSION_STATIC_EXTENSIONS,
  buildCompressionYAML,
  compressionAutoInferenceLabel,
  compressionMatchTypeLabel,
  effectiveCompressionMatchType,
  validateCompressionForm,
  type CompressionAlgorithm,
  type CompressionEnabledMode,
  type CompressionExcludeMatchType,
  type CompressionExcludePathForm,
  type CompressionFormSlice,
  type CompressionIssue,
  type CompressionLayerFormSlice,
  type CompressionUpstreamMode,
} from '../../lib/compressionConfig'

type Layer = 'global' | 'rule' | 'path'

const excludeRowStyle: CSSProperties = {
  display: 'flex',
  gap: '0.5rem',
  alignItems: 'flex-end',
  flexWrap: 'wrap',
}

/**
 * Global `compression` module form (config module doc flow). Shows the
 * effective server defaults but only writes non-default values.
 */
export function GlobalCompressionFormFields({
  form,
  onChange,
}: {
  form: CompressionFormSlice
  onChange: (next: CompressionFormSlice) => void
}) {
  const patch = (fn: (next: CompressionFormSlice) => void) => {
    const next: CompressionFormSlice = { ...form }
    fn(next)
    onChange(next)
  }
  return (
    <FormSection title="静态资源压缩 compression">
      <p className="form-hint">
        仅对 GET 静态资源响应生效，需勾选启用（全局默认关闭）。三层继承：全局 → 规则 → 路径；
        局部未设置的字段继承上层（<code>levels</code> 按编码合并、<code>exclude_paths</code>
        追加到继承列表之后，<code>algorithms</code> / <code>static_extensions</code> /{' '}
        <code>mime_types</code> 整体替换）。
      </p>
      <CompressionCoreFields form={form} patch={patch} layer="global" />
    </FormSection>
  )
}

/**
 * Rule / path local compression form: an override checkbox plus the same
 * fields. Unchecked means "inherit the parent layer" and nothing is written.
 */
export function CompressionLayerFormFields<T extends CompressionLayerFormSlice>({
  form,
  onChange,
  layer,
}: {
  form: T
  onChange: (next: T) => void
  layer: 'rule' | 'path'
}) {
  const patch = (fn: (next: T) => void) => {
    const next = { ...form } as T
    fn(next)
    onChange(next)
  }
  const patchCore = (fn: (next: CompressionFormSlice) => void) => {
    patch((next) => fn(next as CompressionFormSlice))
  }
  return (
    <>
      <FormCheckbox
        label={`覆盖压缩配置（不勾选 = 继承${layer === 'rule' ? '全局' : '规则'}设置）`}
        checked={form.compression_override}
        onChange={(checked) => {
          patch((next) => {
            next.compression_override = checked
          })
        }}
      />
      {form.compression_override ? (
        <CompressionCoreFields form={form} patch={patchCore} layer={layer} />
      ) : (
        <p className="form-hint">
          当前不写入 <code>compression</code> 块，完整继承上层压缩配置。勾选后可覆盖本层：
          <code>enabled</code> 为三态（继承 / 开启 / 关闭），<code>levels</code> 按编码合并、
          <code>exclude_paths</code> 追加到继承列表之后，其余列表整体替换。
        </p>
      )}
    </>
  )
}

function CompressionCoreFields({
  form,
  patch,
  layer,
}: {
  form: CompressionFormSlice
  patch: (fn: (next: CompressionFormSlice) => void) => void
  layer: Layer
}) {
  const validation = validateCompressionForm(form, layer)
  const fieldError = (field: CompressionIssue['field']): string | null =>
    validation.errors.find((issue) => issue.field === field && issue.index === undefined)?.message ?? null
  const rowIssues = (index: number): CompressionIssue[] =>
    validation.issues.filter((issue) => issue.field === 'exclude_paths' && issue.index === index)

  const algorithms = Array.isArray(form.compression_algorithms) ? form.compression_algorithms : []
  const knownAlgorithms = algorithms.filter((algorithm) =>
    COMPRESSION_ALGORITHMS.includes(algorithm as CompressionAlgorithm),
  )
  const unknownAlgorithms = algorithms.filter(
    (algorithm) => !COMPRESSION_ALGORITHMS.includes(algorithm as CompressionAlgorithm),
  )
  const excludePaths = Array.isArray(form.compression_exclude_paths)
    ? form.compression_exclude_paths
    : []
  const globalIssues = validation.issues.filter((issue) => issue.index === undefined)

  const toggleAlgorithm = (algorithm: CompressionAlgorithm, checked: boolean) => {
    patch((next) => {
      const current = Array.isArray(next.compression_algorithms) ? next.compression_algorithms : []
      const kept = current.filter(
        (item) => item !== algorithm && COMPRESSION_ALGORITHMS.includes(item as CompressionAlgorithm),
      )
      const nextList = checked ? [...kept, algorithm] : kept
      next.compression_algorithms = COMPRESSION_ALGORITHMS.filter((item) =>
        nextList.includes(item),
      ) as CompressionAlgorithm[]
    })
  }

  const updateExcludeEntry = (
    index: number,
    entryPatch: Partial<CompressionExcludePathForm>,
  ) => {
    patch((next) => {
      next.compression_exclude_paths = (next.compression_exclude_paths ?? []).map((entry, i) =>
        i === index ? { ...entry, ...entryPatch } : entry,
      )
    })
  }

  const moveExcludeEntry = (index: number, delta: number) => {
    patch((next) => {
      const list = [...(next.compression_exclude_paths ?? [])]
      const target = index + delta
      if (target < 0 || target >= list.length) return
      const tmp = list[index]
      list[index] = list[target]
      list[target] = tmp
      next.compression_exclude_paths = list
    })
  }

  return (
    <>
      {layer === 'global' ? (
        <FormItem
          label="启用静态资源压缩"
          hint="全局默认关闭；关闭时已填写的其它字段会保留在 compression 块里（enabled: false）"
        >
          <FormCheckbox
            label="启用 compression（enabled: true）"
            checked={form.compression_enabled === 'on'}
            onChange={(checked) => {
              patch((next) => {
                next.compression_enabled = checked ? 'on' : 'off'
              })
            }}
          />
        </FormItem>
      ) : (
        <FormSelectField
          label="enabled（三态）"
          hint="省略 = 继承上层 enabled；false = 本层关闭；true = 本层开启"
          value={form.compression_enabled}
          onChange={(event) => {
            const value = event.target.value as CompressionEnabledMode
            patch((next) => {
              next.compression_enabled = value
            })
          }}
        >
          <option value="inherit">继承上层（不写入 enabled）</option>
          <option value="on">开启（enabled: true）</option>
          <option value="off">关闭（enabled: false）</option>
        </FormSelectField>
      )}

      <FormItem
        label="压缩算法 algorithms"
        hint={
          layer === 'global'
            ? `默认：${DEFAULT_COMPRESSION_ALGORITHMS.join(' / ')}；服务端按 Accept-Encoding q 值协商，同 q 时按此顺序取舍`
            : '留空（全不选）= 继承上层；勾选后本层整体替换继承列表。顺序固定为 br → zstd → gzip → deflate'
        }
        error={fieldError('algorithms')}
      >
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.5rem', alignItems: 'center' }}>
          {COMPRESSION_ALGORITHMS.map((algorithm) => (
            <FormCheckbox
              key={algorithm}
              label={COMPRESSION_ALGORITHM_LABELS[algorithm]}
              checked={knownAlgorithms.includes(algorithm)}
              onChange={(checked) => toggleAlgorithm(algorithm, checked)}
            />
          ))}
          {unknownAlgorithms.map((algorithm) => (
            <span key={algorithm} className="badge badge-block" title="未知算法，保存前请移除">
              {algorithm}
              <button
                type="button"
                className="btn btn-sm"
                style={{ marginLeft: '0.25rem' }}
                onClick={() => {
                  patch((next) => {
                    next.compression_algorithms = (next.compression_algorithms ?? []).filter(
                      (item) => item !== algorithm,
                    )
                  })
                }}
              >
                ✕
              </button>
            </span>
          ))}
        </div>
      </FormItem>

      <FormItem
        label="压缩级别 levels"
        hint={`留空 = 服务端默认（br ${DEFAULT_COMPRESSION_LEVELS.br} / zstd ${DEFAULT_COMPRESSION_LEVELS.zstd} / gzip ${DEFAULT_COMPRESSION_LEVELS.gzip} / deflate ${DEFAULT_COMPRESSION_LEVELS.deflate}）${
          layer === 'global' ? '；0 仅 br 表示编码器默认' : '；局部按编码合并，只覆盖填写的编码'
        }`}
        error={fieldError('levels')}
      >
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fit, minmax(9.5rem, 1fr))',
            gap: '0.5rem',
          }}
        >
          {COMPRESSION_ALGORITHMS.map((algorithm) => {
            const range = COMPRESSION_LEVEL_RANGES[algorithm]
            const value = form.compression_levels?.[algorithm]
            return (
              <div key={algorithm} style={{ display: 'flex', flexDirection: 'column', gap: '0.25rem' }}>
                <span className="form-hint">{COMPRESSION_ALGORITHM_LABELS[algorithm]}</span>
                <input
                  className="form-control"
                  type="number"
                  min={range.min}
                  max={range.max}
                  step={1}
                  placeholder={`默认 ${DEFAULT_COMPRESSION_LEVELS[algorithm]}（${range.min}-${range.max}）`}
                  value={value === undefined ? '' : value}
                  onChange={(event) => {
                    const raw = event.target.value
                    patch((next) => {
                      const levels = { ...(next.compression_levels ?? {}) }
                      if (raw === '') {
                        delete levels[algorithm]
                      } else {
                        levels[algorithm] = Number(raw)
                      }
                      next.compression_levels = levels
                    })
                  }}
                />
              </div>
            )
          })}
        </div>
      </FormItem>

      <FormGrid columns={2}>
        <FormField
          label="最小压缩体积 min_size（字节）"
          type="number"
          min={0}
          step={1}
          hint={
            layer === 'global'
              ? `默认 ${DEFAULT_COMPRESSION_MIN_SIZE}；小于该体积的响应不压缩`
              : '留空 = 继承上层（默认 1024）'
          }
          error={fieldError('min_size')}
          value={form.compression_min_size === undefined ? '' : form.compression_min_size}
          onChange={(event) => {
            const raw = event.target.value
            patch((next) => {
              next.compression_min_size = raw === '' ? undefined : Number(raw)
            })
          }}
        />
        <FormField
          label="最大压缩体积 max_size（字节）"
          type="number"
          min={0}
          step={1}
          hint={
            layer === 'global'
              ? '默认 0 = 不限；非 0 时必须 >= min_size'
              : '留空 = 继承上层（默认 0 = 不限）；填 0 可显式取消继承的上限'
          }
          error={fieldError('max_size')}
          value={form.compression_max_size === undefined ? '' : form.compression_max_size}
          onChange={(event) => {
            const raw = event.target.value
            patch((next) => {
              next.compression_max_size = raw === '' ? undefined : Number(raw)
            })
          }}
        />
      </FormGrid>

      <div>
        <FormTextareaField
          label="静态资源后缀 static_extensions"
          rows={3}
          mono
          hint={
            layer === 'global'
              ? `留空 = 内置默认列表（${DEFAULT_COMPRESSION_STATIC_EXTENSIONS.join(' ')}）；后端要求每项以 . 开头`
              : '留空 = 继承上层；填写则整体替换继承列表；后端要求每项以 . 开头'
          }
          placeholder={DEFAULT_COMPRESSION_STATIC_EXTENSIONS.join('\n')}
          value={form.compression_static_extensions.join('\n')}
          onChange={(event) => {
            const list = event.target.value
              .split('\n')
              .map((item) => item.trim())
              .filter((item) => item !== '')
            patch((next) => {
              next.compression_static_extensions = list
              if (list.length > 0) next.compression_static_extensions_empty = false
            })
          }}
        />
        {fieldError('static_extensions') && (
          <p className="form-hint form-hint-warn">✕ {fieldError('static_extensions')}</p>
        )}
        <FormCheckbox
          label="写入空列表 []（关闭后缀过滤：不再限制请求路径后缀）"
          checked={form.compression_static_extensions_empty}
          onChange={(checked) => {
            patch((next) => {
              next.compression_static_extensions_empty = checked
              if (checked) next.compression_static_extensions = []
            })
          }}
        />
      </div>

      <div>
        <FormTextareaField
          label="响应 MIME 类型 mime_types"
          rows={3}
          mono
          hint={
            layer === 'global'
              ? '留空 = 仅用内置可压缩 allowlist；填写后在内置列表基础上追加这些类型'
              : '留空 = 继承上层；填写则整体替换继承列表'
          }
          placeholder="text/plain"
          value={form.compression_mime_types.join('\n')}
          onChange={(event) => {
            const list = event.target.value
              .split('\n')
              .map((item) => item.trim())
              .filter((item) => item !== '')
            patch((next) => {
              next.compression_mime_types = list
              if (list.length > 0) next.compression_mime_types_empty = false
            })
          }}
        />
        {fieldError('mime_types') && (
          <p className="form-hint form-hint-warn">✕ {fieldError('mime_types')}</p>
        )}
        {layer !== 'global' && (
          <FormCheckbox
            label="写入空列表 []（清空继承的自定义 MIME，仅保留内置 allowlist）"
            checked={form.compression_mime_types_empty}
            onChange={(checked) => {
              patch((next) => {
                next.compression_mime_types_empty = checked
                if (checked) next.compression_mime_types = []
              })
            }}
          />
        )}
      </div>

      <div>
        <p className="form-label">
          <span className="form-label-text">排除路径 exclude_paths</span>
        </p>
        <p className="form-hint">
          有序匹配、首条命中生效；<code>auto</code> 推断与后端一致（正则元字符 → regexp、结尾{' '}
          <code>/</code> 或 <code>*</code> → prefix、否则 exact）。
          {layer !== 'global' && '本层条目追加到继承列表之后（继承条目的排除仍然优先）。'}
        </p>

        {excludePaths.length === 0 && <p className="form-hint">暂无排除路径。</p>}

        {excludePaths.map((entry, index) => {
          const issues = rowIssues(index)
          return (
            <div key={index}>
              <div style={excludeRowStyle}>
                <span className="form-hint" style={{ minWidth: '1.25rem', textAlign: 'right' }}>
                  {index + 1}
                </span>
                <div style={{ flex: '1 1 14rem', minWidth: 0 }}>
                  <FormField
                    label={index === 0 ? '路径（match）' : ''}
                    placeholder="/api/ 或 ^/download/.*$"
                    value={entry.match}
                    onChange={(event) => updateExcludeEntry(index, { match: event.target.value })}
                  />
                </div>
                <div style={{ width: '10.5rem' }}>
                  <FormSelectField
                    label={index === 0 ? '匹配方式' : ''}
                    value={entry.match_type}
                    onChange={(event) =>
                      updateExcludeEntry(index, {
                        match_type: event.target.value as CompressionExcludeMatchType,
                      })
                    }
                  >
                    {COMPRESSION_EXCLUDE_MATCH_TYPES.map((type) => (
                      <option key={type} value={type}>
                        {COMPRESSION_EXCLUDE_TYPE_LABELS[type]}
                      </option>
                    ))}
                  </FormSelectField>
                </div>
                <div
                  style={{
                    display: 'flex',
                    gap: '0.25rem',
                    alignItems: 'center',
                    paddingBottom: '0.4rem',
                  }}
                >
                  {entry.match_type === 'auto' && entry.match.trim() !== '' && (
                    <span className="badge" title="auto 推断出的实际匹配方式">
                      {compressionMatchTypeLabel({ ...entry, match_type: 'auto' })}
                    </span>
                  )}
                  <button
                    type="button"
                    className="btn btn-sm"
                    title="上移"
                    disabled={index === 0}
                    onClick={() => moveExcludeEntry(index, -1)}
                  >
                    ↑
                  </button>
                  <button
                    type="button"
                    className="btn btn-sm"
                    title="下移"
                    disabled={index === excludePaths.length - 1}
                    onClick={() => moveExcludeEntry(index, 1)}
                  >
                    ↓
                  </button>
                  <button
                    type="button"
                    className="btn btn-sm"
                    title="删除"
                    onClick={() => {
                      patch((next) => {
                        next.compression_exclude_paths = (next.compression_exclude_paths ?? []).filter(
                          (_, i) => i !== index,
                        )
                      })
                    }}
                  >
                    ✕
                  </button>
                </div>
              </div>
              {issues.map((issue, issueIndex) => (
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

        <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center', marginTop: '0.25rem' }}>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => {
              patch((next) => {
                next.compression_exclude_paths = [
                  ...(next.compression_exclude_paths ?? []),
                  { match: '', match_type: 'auto' },
                ]
              })
            }}
          >
            + 添加排除路径
          </button>
          <span className="form-hint">
            auto 推断示例：<code>{compressionAutoInferenceLabel({ match: '/static/*', match_type: 'auto' })}</code>
          </span>
        </div>
      </div>

      <FormSelectField
        label="上游 Accept-Encoding 策略 upstream_accept_encoding"
        hint={
          layer === 'global'
            ? 'passthrough（默认）透传客户端请求头；prefer_identity 对命中静态资源策略的请求发 identity，由 ingress 压缩。与 backend.cache 组合时推荐 prefer_identity'
            : '继承上层（默认 passthrough）；prefer_identity 由 ingress 选择编码，便于缓存存 identity'
        }
        value={form.compression_upstream_accept_encoding}
        onChange={(event) => {
          const value = event.target.value as CompressionUpstreamMode
          patch((next) => {
            next.compression_upstream_accept_encoding = value
          })
        }}
      >
        {layer !== 'global' && <option value="">{COMPRESSION_UPSTREAM_MODE_LABELS['']}</option>}
        {COMPRESSION_UPSTREAM_MODES.map((mode) => (
          <option key={mode} value={mode}>
            {COMPRESSION_UPSTREAM_MODE_LABELS[mode]}
          </option>
        ))}
      </FormSelectField>

      {globalIssues.length > 0 ? (
        <div>
          {validation.errors.length > 0 && (
            <p className="form-hint form-hint-warn">
              ✕ {validation.errors.length} 个错误（{layer === 'global' ? '修正后才能应用' : '修正后才能保存'}）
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
      ) : (
        <p className="form-hint">✓ 压缩配置校验通过</p>
      )}

      <details style={{ marginTop: '0.25rem' }}>
        <summary className="form-hint" style={{ cursor: 'pointer' }}>
          预览将写入 ingress.yaml 的 compression 片段
        </summary>
        <pre
          className="form-hint"
          style={{
            whiteSpace: 'pre-wrap',
            margin: '0.25rem 0 0',
            padding: '0.5rem',
            border: '1px solid rgba(127,127,127,0.25)',
            borderRadius: '4px',
          }}
        >
          {buildCompressionYAML(form, layer)}
        </pre>
      </details>
    </>
  )
}

/** Re-exported for callers that only need the effective match type of a row. */
export { effectiveCompressionMatchType }
