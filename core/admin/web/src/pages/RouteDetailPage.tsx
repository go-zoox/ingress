import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useParams, useNavigate, useSearchParams } from 'react-router-dom'
import { Copy, Network, ScrollText, Search, Settings2, Shield } from 'lucide-react'
import { investigateLink, logsLink, routesTabLink, wafLink } from '../lib/deepLinks'
import { PageHeader } from '../components/PageHeader'
import { DetailMetricsToolbar } from '../components/DetailMetricsToolbar'
import { WafRuleTooltip } from '../components/WafRuleTooltip'
import { useWafRuleLookup } from '../hooks/useWafRuleLookup'
import { useDetailMetricsRange } from '../hooks/useDetailMetricsRange'
import { useSSE } from '../hooks/useSSE'
import { api, type MetricsDelta, type RouteDetail, type RouteMetrics } from '../api/client'
import { RouteDetailCharts } from '../components/routes/RouteDetailCharts'
import { RouteScopeBar } from '../components/routes/RouteScopeBar'
import { OverviewDelta } from '../components/OverviewDelta'
import { parseRouteScopeFromSearchParams } from '../lib/routeScope'
import {
  detailPatchWindowMismatch,
  mergeDetailMetricsPatch,
} from '../lib/detailMetricsMerge'
import { snapshotMatchesRange, sseParamsForRange } from '../lib/overviewRange'

const TAB_REFRESH_MS = 5000

type TabKey = 'logs' | 'waf' | 'cache'

type AuthExcludeDetail = {
  exclude_paths: string[]
  exclude_count: number
}

/**
 * Read `auth.exclude_paths` / `auth.exclude_count` from the route detail payload.
 * The Go side may not have added these fields yet (and nil slices serialize as
 * null), so normalize defensively instead of trusting the `RouteDetail` type.
 */
function normalizeAuthExcludeDetail(auth: NonNullable<RouteDetail['auth']>): AuthExcludeDetail {
  const raw = auth as unknown as { exclude_paths?: unknown; exclude_count?: unknown }
  const excludePaths = Array.isArray(raw.exclude_paths)
    ? raw.exclude_paths.filter((path): path is string => typeof path === 'string')
    : []
  const excludeCount =
    typeof raw.exclude_count === 'number' && Number.isFinite(raw.exclude_count)
      ? raw.exclude_count
      : excludePaths.length
  return {
    exclude_paths: excludePaths,
    exclude_count: Math.max(excludeCount, excludePaths.length),
  }
}

export function RouteDetailPage() {
  const { ruleIndex, pathIndex } = useParams<{ ruleIndex: string; pathIndex: string }>()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [detail, setDetail] = useState<RouteDetail | null>(null)
  const [metrics, setMetrics] = useState<RouteMetrics | null>(null)
  const [metricsLoading, setMetricsLoading] = useState(true)
  const [activeTab, setActiveTab] = useState<TabKey>('logs')
  const {
    metricsRange,
    setMetricsRange,
    liveEnabled,
    setLiveEnabled,
    streaming,
    rangeQuery,
  } = useDetailMetricsRange()
  const [err, setErr] = useState('')
  const [loading, setLoading] = useState(true)
  const [scopeOptions, setScopeOptions] = useState<{
    hosts: Array<{ name: string; count: number }>
    paths: Array<{ name: string; count: number }>
  }>({ hosts: [], paths: [] })
  const metricsFetchRef = useRef(0)
  const restLoadedRef = useRef(false)
  const metricsRef = useRef<RouteMetrics | null>(null)

  const ri = Number(ruleIndex)
  const pi = Number(pathIndex)

  const scope = parseRouteScopeFromSearchParams(searchParams)
  const { host: scopeHost, path: scopePath, pathMatch: pathMatchParam } = scope

  const sseRange = useMemo(() => sseParamsForRange(metricsRange), [metricsRange])
  const sseOptions = useMemo(
    () => ({
      ...sseRange,
      enabled: streaming && !isNaN(ri) && !isNaN(pi),
      ri: String(ri),
      pi: String(pi),
      host: scopeHost || undefined,
      path: scopePath || undefined,
      path_match: pathMatchParam === 'exact' ? 'exact' : 'prefix',
    }),
    [sseRange, streaming, ri, pi, scopeHost, scopePath, pathMatchParam],
  )
  const { detailMetricsPatch, detailMetricsSnapshot } = useSSE(['route_metrics'], sseOptions)

  useEffect(() => {
    if (isNaN(ri) || isNaN(pi)) {
      setErr('无效的路由索引')
      setLoading(false)
      return
    }

    setLoading(true)
    api.routeDetail(ri, pi)
      .catch((e: Error) => {
        setErr(e.message)
        return null
      })
      .then((d) => {
        setDetail(d)
        setLoading(false)
      })
  }, [ri, pi])

  const fetchRouteMetrics = useCallback(() => {
    if (isNaN(ri) || isNaN(pi)) return
    const fetchId = ++metricsFetchRef.current
    setMetricsLoading(true)
    const scopeParams = {
      host: scopeHost || undefined,
      path: scopePath || undefined,
      path_match: pathMatchParam === 'exact' ? ('exact' as const) : ('prefix' as const),
    }
    Promise.all([
      api.routeMetrics(ri, pi, rangeQuery, scopeParams),
      api.routeMetrics(ri, pi, rangeQuery),
    ])
      .then(([scoped, unscoped]) => {
        if (fetchId !== metricsFetchRef.current) return
        restLoadedRef.current = true
        metricsRef.current = scoped
        setMetrics(scoped)
        setScopeOptions({
          hosts: unscoped.scope_hosts ?? unscoped.top_hosts ?? [],
          paths: unscoped.scope_paths ?? unscoped.top_paths ?? [],
        })
        setMetricsLoading(false)
      })
      .catch(() => {
        if (fetchId !== metricsFetchRef.current) return
        restLoadedRef.current = false
        metricsRef.current = null
        setMetrics(null)
        setMetricsLoading(false)
      })
  }, [ri, pi, rangeQuery, scopeHost, scopePath, pathMatchParam])

  useEffect(() => {
    if (isNaN(ri) || isNaN(pi)) return
    restLoadedRef.current = false
    metricsRef.current = null
    fetchRouteMetrics()
  }, [fetchRouteMetrics, ri, pi])

  useEffect(() => {
    if (!streaming || !detailMetricsSnapshot) return
    if (!restLoadedRef.current && detailMetricsSnapshot.seq <= 1) return
    const incoming = detailMetricsSnapshot.metrics as RouteMetrics
    if (!snapshotMatchesRange(incoming, metricsRange)) return
    metricsRef.current = incoming
    setMetrics(incoming)
    setMetricsLoading(false)
  }, [streaming, detailMetricsSnapshot?.seq, metricsRange, detailMetricsSnapshot])

  useEffect(() => {
    if (!streaming || !detailMetricsPatch) return
    if (!restLoadedRef.current || !metricsRef.current) return
    if (detailPatchWindowMismatch(detailMetricsPatch, metricsRange, sseRange.window)) return
    const merged = mergeDetailMetricsPatch(metricsRef.current, detailMetricsPatch, metricsRange)
    if (!merged) return
    metricsRef.current = merged
    setMetrics(merged)
  }, [streaming, detailMetricsPatch, metricsRange, sseRange.window])

  if (loading) {
    return (
      <div className="page">
        <PageHeader title="路由详情" desc="加载中…" />
        <p style={{ color: 'var(--text-muted)' }}>加载中…</p>
      </div>
    )
  }

  if (err || !detail) {
    return (
      <div className="page">
        <PageHeader title="路由详情" desc="路由详情" />
        {err && <p className="err">{err}</p>}
        <button type="button" className="btn" onClick={() => navigate('/routes')}>
          返回路由列表
        </button>
      </div>
    )
  }

  const viewHost = scopeHost || detail.host
  const viewPath = scopePath || detail.path
  const hasScope = Boolean(scopeHost || scopePath)
  const authExclude = detail.auth ? normalizeAuthExcludeDetail(detail.auth) : null
  const showAuthExclude =
    authExclude !== null &&
    (authExclude.exclude_count > 0 || authExclude.exclude_paths.length > 0)

  const tabs: { key: TabKey; label: string }[] = [
    { key: 'logs', label: '访问日志' },
    { key: 'waf', label: 'WAF 事件' },
    { key: 'cache', label: '缓存统计' },
  ]

  return (
    <div className="page">
      <PageHeader
        title={`路由详情 — ${viewHost}${viewPath}`}
        desc={
          hasScope
            ? `观测范围 · 规则 #${detail.rule_index} · 配置 Host ${detail.host}`
            : `规则 #${detail.rule_index} · 路径 #${detail.path_index}`
        }
        actions={
          <>
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              title="基于该规则创建副本"
              onClick={() => navigate(`/routes?copy=${detail.rule_index}`)}
            >
              <Copy size={14} aria-hidden /> 复制路由
            </button>
            <Link
              to={investigateLink({
                host: viewHost,
                path: viewPath,
                ri: detail.rule_index,
                pi: detail.path_index,
              })}
              className="btn btn-primary btn-sm"
            >
              <Search size={14} aria-hidden /> 调查此路由
            </Link>
            <Link
              to={logsLink({ host: viewHost, log: 'access' })}
              className="btn btn-ghost btn-sm"
            >
              <ScrollText size={14} aria-hidden /> 日志
            </Link>
            <Link
              to={wafLink({ host: viewHost, path: viewPath })}
              className="btn btn-ghost btn-sm"
            >
              <Shield size={14} aria-hidden /> WAF
            </Link>
            <Link
              to={routesTabLink('topology', {
                highlight_ri: detail.rule_index,
                highlight_pi: detail.path_index,
              })}
              className="btn btn-ghost btn-sm"
            >
              <Network size={14} aria-hidden /> 拓扑
            </Link>
            <Link to="/config" className="btn btn-ghost btn-sm">
              <Settings2 size={14} aria-hidden /> 配置
            </Link>
          </>
        }
      />

      <DetailMetricsToolbar
        metricsRange={metricsRange}
        onRangeChange={setMetricsRange}
        liveEnabled={liveEnabled}
        onLiveToggle={setLiveEnabled}
      />

      <RouteScopeBar
        ruleIndex={detail.rule_index}
        pathIndex={detail.path_index}
        ruleHost={detail.host}
        configPath={detail.path}
        scope={scope}
        hostOptions={scopeOptions.hosts}
        pathOptions={scopeOptions.paths}
      />

      <div className="route-detail-grid">
        {/* Left: Configuration Overview */}
        <div className="route-detail-left">
          <div className="panel">
            <div className="panel-head">
              <h2>配置概览</h2>
            </div>
            <div className="panel-body">
              <dl className="route-detail-dl">
                <dt>Host</dt>
                <dd><code>{detail.host}</code></dd>

                <dt>Path</dt>
                <dd><code>{detail.path}</code></dd>

                <dt>Backend</dt>
                <dd>
                  <span className="badge badge-exact">{detail.backend.type}</span>{' '}
                  <code>{detail.backend.target}</code>
                </dd>

                {detail.auth && (
                  <>
                    <dt>认证</dt>
                    <dd>
                      <span className={`badge ${detail.auth.enabled ? 'badge-block' : 'badge-audit'}`}>
                        {detail.auth.summary || detail.auth.type}
                      </span>
                      {showAuthExclude && authExclude && (
                        <>
                          {' · '}
                          免认证 {authExclude.exclude_count} 条
                        </>
                      )}
                    </dd>
                    {showAuthExclude && authExclude && (
                      <>
                        <dt>免认证路径</dt>
                        <dd>
                          <ul style={{ margin: 0, paddingLeft: '1.1rem' }}>
                            {authExclude.exclude_paths.map((path, index) => (
                              <li key={`${index}-${path}`}><code>{path}</code></li>
                            ))}
                            {authExclude.exclude_paths.length === 0 && (
                              <li className="form-hint">服务端未返回明细</li>
                            )}
                          </ul>
                          {authExclude.exclude_count > authExclude.exclude_paths.length && (
                            <p className="form-hint">
                              仅展示前 {authExclude.exclude_paths.length} 条
                            </p>
                          )}
                        </dd>
                      </>
                    )}
                  </>
                )}

                {detail.cache && (
                  <>
                    <dt>缓存</dt>
                    <dd>
                      <span className="badge badge-exact">已启用</span>{' '}
                      TTL {detail.cache.ttl}s · {detail.cache.max_body_kb}KB 上限
                      {detail.cache.path_rules ? (
                        <> · {detail.cache.path_rules} 条路径规则（default={detail.cache.default || 'cache'}）</>
                      ) : null}
                    </dd>
                  </>
                )}

                {detail.health_check && (
                  <>
                    <dt>健康检查</dt>
                    <dd>
                      <span className="badge badge-exact">已启用</span>{' '}
                      {detail.health_check.method} {detail.health_check.path}
                      {'health_status' in detail && (
                        <span className={`badge ${detail.health_status === 'up' ? 'badge-exact' : 'badge-block'}`} style={{ marginLeft: 8 }}>
                          {String(detail.health_status === 'up' ? '✓ UP' : '✗ DOWN')}
                        </span>
                      )}
                    </dd>
                  </>
                )}

                {detail.waf && (
                  <>
                    <dt>WAF</dt>
                    <dd>
                      {detail.waf.patched ? (
                        <span className="badge badge-wildcard">已覆盖</span>
                      ) : (
                        <span className="badge badge-audit">继承全局</span>
                      )}
                    </dd>
                  </>
                )}

                {detail.ip_allowlist && (
                  <>
                    <dt>IP 白名单</dt>
                    <dd>
                      {detail.ip_allowlist.enabled ? (
                        <>
                          <span className="badge badge-block">已启用</span>{' '}
                          allow {detail.ip_allowlist.allow_count} 条
                          {detail.ip_allowlist.deny_count > 0
                            ? ` · deny ${detail.ip_allowlist.deny_count} 条`
                            : ''}
                          {(detail.ip_allowlist.bypass_count ?? 0) > 0
                            ? ` · 公开路径 ${detail.ip_allowlist.bypass_count} 条`
                            : ''}
                          {' · '}
                          客户端 IP：
                          {detail.ip_allowlist.client_ip_mode === 'trusted_proxies'
                            ? `受信代理 ${(detail.ip_allowlist.trusted_proxies ?? []).length} 个网段`
                            : detail.ip_allowlist.client_ip_mode === 'trust_proxy'
                              ? '旧 trust_proxy（X-Forwarded-For）'
                              : '仅 RemoteAddr'}
                          {' · '}
                          拦截 {detail.ip_allowlist.block_status || 403}
                        </>
                      ) : (
                        <span className="badge badge-audit">未限制</span>
                      )}
                    </dd>
                  </>
                )}
              </dl>
            </div>
          </div>
        </div>

        {/* Right: Real-time Metrics */}
        <div className="route-detail-right">
          <div className="panel">
            <div className="panel-head">
              <h2>实时指标</h2>
            </div>
            <div className="panel-body">
              {metricsLoading && !metrics ? (
                <p className="empty-hint">加载中…</p>
              ) : metrics ? (
                <RouteMetricsKpis metrics={metrics} />
              ) : (
                <p className="empty-hint">暂无指标数据</p>
              )}
            </div>
          </div>

          {/* Health check status */}
          {detail.health_check && (
            <div className="panel" style={{ marginTop: 16 }}>
              <div className="panel-head">
                <h2>健康检查状态</h2>
              </div>
              <div className="panel-body">
                <div className="health-status-row">
                  <span className={`health-dot ${'health_status' in detail && detail.health_status === 'down' ? 'down' : 'up'}`}></span>
                  <span>{'health_status' in detail && detail.health_status === 'down' ? 'DOWN' : 'UP'}</span>
                  <span className="health-check-url">
                    {detail.health_check.method} {detail.health_check.path}
                  </span>
                </div>
              </div>
            </div>
          )}
        </div>
      </div>

      {metrics ? (
        <RouteDetailCharts
          detail={detail}
          metrics={metrics}
          scopeHost={scopeHost || undefined}
          scopePath={scopePath || undefined}
          pathMatch={pathMatchParam}
        />
      ) : null}

      {/* Bottom: Tab content */}
      <div className="panel" style={{ marginTop: 20 }}>
        <div className="panel-head">
          <div className="route-detail-tabs">
            {tabs.map((t) => (
              <button
                key={t.key}
                type="button"
                className={`config-view-tab ${activeTab === t.key ? 'active' : ''}`}
                onClick={() => setActiveTab(t.key)}
              >
                {t.label}
              </button>
            ))}
          </div>
        </div>
        <div className="panel-body">
          {activeTab === 'logs' && (
            <RouteLogsTab
              ruleIndex={detail.rule_index}
              pathIndex={detail.path_index}
              scopeHost={scopeHost || undefined}
              scopePath={scopePath || undefined}
              pathMatch={pathMatchParam}
              refreshMs={streaming ? TAB_REFRESH_MS : 0}
            />
          )}
          {activeTab === 'waf' && (
            <RouteWAFTab
              ruleIndex={detail.rule_index}
              pathIndex={detail.path_index}
              scopeHost={scopeHost || undefined}
              scopePath={scopePath || undefined}
              pathMatch={pathMatchParam}
              refreshMs={streaming ? TAB_REFRESH_MS : 0}
            />
          )}
          {activeTab === 'cache' && (
            <RouteCacheTab detail={detail} metrics={metrics} />
          )}
        </div>
      </div>
    </div>
  )
}

/** Sub-component: Access logs filtered by route indices */
function RouteLogsTab({
  ruleIndex,
  pathIndex,
  scopeHost,
  scopePath,
  pathMatch,
  refreshMs,
}: {
  ruleIndex: number
  pathIndex: number
  scopeHost?: string
  scopePath?: string
  pathMatch: string
  refreshMs: number
}) {
  const [lines, setLines] = useState<string[]>([])
  const [loading, setLoading] = useState(true)
  const mountedRef = useRef(false)

  const fetchLogs = useCallback(() => {
    if (!mountedRef.current) setLoading(true)
    api
      .logs({
        ri: ruleIndex,
        pi: pathIndex,
        limit: 500,
        host: scopeHost,
        path: scopePath,
        path_match: pathMatch === 'exact' ? 'exact' : 'prefix',
      })
      .then((r) => {
        const out = r.lines || []
        setLines(out.length > 100 ? out.slice(-100) : out)
        setLoading(false)
        mountedRef.current = true
      })
      .catch(() => {
        setLines([])
        setLoading(false)
        mountedRef.current = true
      })
  }, [ruleIndex, pathIndex, scopeHost, scopePath, pathMatch])

  useEffect(() => {
    fetchLogs()
    if (refreshMs <= 0) return
    const id = window.setInterval(fetchLogs, refreshMs)
    return () => window.clearInterval(id)
  }, [fetchLogs, refreshMs])

  if (loading && lines.length === 0) return <p className="empty-hint">加载中…</p>
  if (lines.length === 0) return <p className="empty-hint">暂无访问日志</p>

  return (
    <div className="log-lines log-lines-live">
      {lines.map((line, i) => (
        <div key={i} className="log-line">{line}</div>
      ))}
    </div>
  )
}

/** Sub-component: WAF events filtered by route indices */
function RouteWAFTab({
  ruleIndex,
  pathIndex,
  scopeHost,
  scopePath,
  pathMatch,
  refreshMs,
}: {
  ruleIndex: number
  pathIndex: number
  scopeHost?: string
  scopePath?: string
  pathMatch: string
  refreshMs: number
}) {
  const { lookup: ruleLookup } = useWafRuleLookup()
  const [events, setEvents] = useState<{ id: number; action: string; rule: string; client_ip: string; created_at: string }[]>([])
  const [loading, setLoading] = useState(true)
  const mountedRef = useRef(false)

  const fetchEvents = useCallback(() => {
    if (!mountedRef.current) setLoading(true)
    api
      .wafEvents({
        ri: ruleIndex,
        pi: pathIndex,
        limit: 50,
        host: scopeHost,
        path: scopePath,
        path_match: pathMatch === 'exact' ? 'exact' : 'prefix',
      })
      .then((data) => {
        setEvents(Array.isArray(data) ? data.slice(0, 50) : [])
        setLoading(false)
        mountedRef.current = true
      })
      .catch(() => {
        setEvents([])
        setLoading(false)
        mountedRef.current = true
      })
  }, [ruleIndex, pathIndex, scopeHost, scopePath, pathMatch])

  useEffect(() => {
    fetchEvents()
    if (refreshMs <= 0) return
    const id = window.setInterval(fetchEvents, refreshMs)
    return () => window.clearInterval(id)
  }, [fetchEvents, refreshMs])

  if (loading && events.length === 0) return <p className="empty-hint">加载中…</p>
  if (events.length === 0) return <p className="empty-hint">暂无 WAF 事件</p>

  return (
    <table className="data">
      <thead>
        <tr>
          <th>时间</th>
          <th>动作</th>
          <th>规则</th>
          <th>客户端 IP</th>
        </tr>
      </thead>
      <tbody>
        {events.map((e) => (
          <tr key={e.id}>
            <td>{new Date(e.created_at).toLocaleString()}</td>
            <td><span className={`badge badge-${e.action}`}>{e.action}</span></td>
            <td>
              <WafRuleTooltip rule={e.rule} lookup={ruleLookup} />
            </td>
            <td>{e.client_ip}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

const emptyDelta: MetricsDelta = {
  total_pct: 0,
  rpm_pct: 0,
  error_rate_delta: 0,
  cache_hit_delta: 0,
  waf_blocks_delta: 0,
  p95_delta_ms: 0,
  has_previous: false,
}

function RouteMetricsKpis({ metrics }: { metrics: RouteMetrics }) {
  const delta: MetricsDelta = metrics.delta ?? emptyDelta
  const sparkCounts = (metrics.timeline ?? []).map((b) => b.count)
  const sparkErrors = (metrics.timeline ?? []).map((b) => b.error_rate ?? 0)

  return (
    <div className="route-metrics-cards">
      <RouteMetricCard
        label="次/分"
        value={metrics.rpm.toFixed(1)}
        spark={sparkCounts}
        sparkTone="var(--accent)"
        delta={<OverviewDelta delta={delta} kind="pct" value={delta.rpm_pct ?? delta.total_pct} />}
      />
      <RouteMetricCard
        label="延迟 P95"
        value={`${metrics.p95_ms.toFixed(0)}ms`}
        sub={`P50 ${metrics.p50_ms.toFixed(0)}ms`}
        delta={<OverviewDelta delta={delta} kind="ms" value={delta.p95_delta_ms} badIfUp />}
      />
      <RouteMetricCard
        label="错误率"
        value={`${metrics.error_rate.toFixed(1)}%`}
        spark={sparkErrors}
        sparkTone="var(--danger)"
        valueTone={metrics.error_rate > 5 ? 'danger' : undefined}
        delta={<OverviewDelta delta={delta} kind="pp" value={delta.error_rate_delta} badIfUp />}
      />
      <RouteMetricCard
        label="缓存命中"
        value={`${metrics.cache_hit_rate.toFixed(1)}%`}
        delta={<OverviewDelta delta={delta} kind="pp" value={delta.cache_hit_delta} badIfUp={false} />}
      />
      <RouteMetricCard
        label="请求总数"
        value={String(metrics.total)}
        spark={sparkCounts}
        sparkTone="var(--ok)"
        delta={<OverviewDelta delta={delta} kind="pct" value={delta.total_pct} />}
      />
      {(metrics.host_traffic?.length ?? 0) === 1 ? (
        <RouteMetricCard
          label="独立访客 UV"
          value={String(metrics.host_traffic![0].uv)}
          sub={`PV ${metrics.host_traffic![0].pv}`}
        />
      ) : null}
      {(metrics.waf_blocks ?? 0) > 0 ? (
        <RouteMetricCard
          label="WAF 拦截"
          value={String(metrics.waf_blocks)}
          delta={<OverviewDelta delta={delta} kind="count" value={delta.waf_blocks_delta} badIfUp />}
        />
      ) : null}
    </div>
  )
}

function RouteMetricCard({
  label,
  value,
  sub,
  spark,
  sparkTone,
  valueTone,
  delta,
}: {
  label: string
  value: string
  sub?: string
  spark?: number[]
  sparkTone?: string
  valueTone?: 'danger'
  delta?: ReactNode
}) {
  return (
    <div className="route-metric-card route-metric-card-rich">
      <div className="label">{label}</div>
      <div className={`value${valueTone === 'danger' ? ' text-danger' : ''}`}>{value}</div>
      {sub ? <div className="route-metric-sub">{sub}</div> : null}
      {spark && spark.length > 1 ? (
        <div className="kpi-sparkline" aria-hidden>
          {spark.map((v, i) => {
            const max = Math.max(1, ...spark)
            return (
              <span
                key={i}
                style={{
                  height: `${Math.max(4, (v / max) * 100)}%`,
                  background: sparkTone ?? 'var(--accent)',
                }}
              />
            )
          })}
        </div>
      ) : null}
      {delta ? <div className="route-metric-delta">{delta}</div> : null}
    </div>
  )
}

/** Sub-component: Cache statistics */
function RouteCacheTab({
  detail,
  metrics,
}: {
  detail: RouteDetail
  metrics: RouteMetrics | null
}) {
  const [overview, setOverview] = useState<{
    global: { enabled: boolean; engine: string; ttl: number }
    stats: { hit_rate: number; total_requests: number; cache_hits: number }
  } | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    api.cacheOverview().then((data) => {
      setOverview(data as never)
      setLoading(false)
    }).catch(() => {
      setOverview(null)
      setLoading(false)
    })
  }, [])

  const routeCache = metrics?.route_cache

  if (!detail.cache?.enabled && !routeCache?.enabled) {
    return <p className="empty-hint">此路由未启用 HTTP 响应缓存（backend.cache）</p>
  }

  if (loading && !routeCache) return <p className="empty-hint">加载中…</p>

  return (
    <>
      {routeCache ? (
        <dl className="route-detail-dl" style={{ marginBottom: 16 }}>
          <dt>本路由命中率</dt>
          <dd>
            {routeCache.hit_rate.toFixed(1)}%（{routeCache.hits}/{routeCache.total} · 窗口 {metrics?.window}）
          </dd>
          <dt>路由 TTL</dt>
          <dd>{routeCache.ttl}s</dd>
          <dt>Body 上限</dt>
          <dd>{routeCache.max_body_kb} KB</dd>
        </dl>
      ) : null}
      {overview ? (
        <dl className="route-detail-dl">
          <dt>缓存引擎</dt>
          <dd>
            {overview.global.engine} {overview.global.enabled ? '(已启用)' : '(未启用)'}
          </dd>
          <dt>全局 TTL</dt>
          <dd>{overview.global.ttl}s</dd>
          <dt>全站命中率</dt>
          <dd>{(overview.stats.hit_rate * 100).toFixed(1)}%</dd>
        </dl>
      ) : (
        <p className="empty-hint">暂无全局缓存概览</p>
      )}
    </>
  )
}
