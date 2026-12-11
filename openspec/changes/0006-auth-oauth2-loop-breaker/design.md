# design: 0006-auth-oauth2-loop-breaker

> 结论先行：**不改 OAuth2 协议、不换 session 存储**。在「未登录即将 302 去登录页」这一个判定点加
> **按浏览器会话的跳转次数熔断**；把 state→originalURL 的 flow 表移到独立小 cookie，并给 session cookie
> 加体积预算；关键事件用进程级原子计数 + 结构化日志暴露。
> 熔断优先于 v1.22.1 的 `r1.` 一次性重试：r1. 要求「回调这一跳被处理」，而事故中回调根本没到 ingress，
> 重试链从未建立；因此必须在**跳转发起前**拦截，retry 也计入 bounce，否则循环可借 retry 绕过。

## 1. 决策记录

| 决策 | 选择 | 理由 |
|---|---|---|
| 熔断维度 | 浏览器会话（session cookie 内 `{count, first_ts}`） | 同一浏览器循环才有意义；不引入全局/进程级状态，避免误伤其他用户 |
| 判定位置 | `ValidateOAuth2` 的「未登录 → 准备 302」分支最前 | 受保护页面、静态资源、r1. retry、回调后回 `/` 全部经过同一入口 |
| 阈值 | 3 次 / 60s | 正常登录最多 1 次跳转，失败留 2 次重试余量；第 4 次即熔断 |
| 熔断动作 | 401 error_pages + `X-Ingress-Auth-Loop: 1` | 页面能给人看、响应头给自动化排查；不 302 才能终止循环 |
| 与 r1. 的关系 | 熔断判断先于 retry 分支 | 回调没被处理时 r1. 永远不会触发；且 retry 也必须计数，否则可绕过 |
| flow 存储 | 独立 cookie `ingress_oauth2_flow`，session 兼容回退 | flow 与身份解耦；session 不再随并发登录数增长，回调跨副本仍可读 |
| session 体积 | 写前估算，超 `max_bytes` 裁剪并告警 | client-side cookie 被浏览器丢弃是循环成因之一，必须先自保 |
| 指标 | 进程级 atomic → admin metrics overview `auth_oauth2` | 零新依赖、单副本够用；同时打结构化日志便于 grep |
| 默认值 | 熔断启用、flow cookie 启用、3584B | 默认安全；未触发时不改变现有行为 |
| 配置兼容 | 新配置项全部可选，零值 = 默认 | 老 YAML 不改也能获得保护 |

## 2. 授权循环状态机

会话键 `ingress_oauth2_bounce`（值 `{"count":N,"first_ts":unix}`，极小，避免自身撑大 cookie）：

```
                 ┌──────────────────────────────────────────────┐
                 │  未登录访问受保护路径（任何入口）             │
                 └───────────────┬──────────────────────────────┘
                                 ▼
                    enabled? ──no──▶ 直接 302 去登录页（原行为）
                                 │yes
                                 ▼
                now - first_ts > window_seconds ? ──yes──▶ count=0, first_ts=now
                                 │no
                                 ▼
                        count >= max_redirects ?
                          │yes                     │no
                          ▼                        ▼
           count++（仍记录）                   count++
           401 + X-Ingress-Auth-Loop:1         302 登录页
           熔断页（含清除 cookie 指引）        （r1. 重试同样走这里，计数后 302）
                          │
                          │ 回调成功 / 已有登录会话 / 显式退出
                          ▼
                 clear（删除 bounce 键）
```

- **窗口**：`first_ts` 只在窗口过期时刷新；窗口内成功登录则清零。
- **计数上限**：熔断后继续 `count++`（仍记录，便于排查），但不影响判定。
- **幂等**：同一请求只调用一次判定；OIDC 复用同一 `ValidateOAuth2` 路径。

## 3. 配置项与默认值

```yaml
auth:
  type: oauth2
  oauth2:
    provider: doreamon
    loop_breaker:
      enabled: true          # bool 指针，未配置=nil=启用
      max_redirects: 3       # <=0 用默认 3
      window_seconds: 60     # <=0 用默认 60
    cookies:
      flow_cookie: true      # bool 指针，未配置=nil=启用
      max_bytes: 3584        # <=0 用默认 3584
```

- 结构体：`OAuth2Auth.LoopBreaker OAuth2LoopBreaker`、`OAuth2Auth.Cookies OAuth2Cookies`；
- 默认值在运行时函数 `oauth2LoopBreakerSettings` / `oauth2FlowCookieEnabled` / `oauth2SessionMaxBytes`
  解析，**不**在反序列化时写死，保证「零值即默认」对直接构造结构体的调用方（测试、OIDC 复制）一致；
- 校验：`max_redirects < 0`、`window_seconds < 0`、`0 < max_bytes < 1024` 拒绝
  （`<1024` 连最小身份 JSON + 属性都放不下，等于必然裁剪）。

## 4. cookie 体积预算（4096 上限）

Cookie 通用约束：`Set-Cookie: name=value; attrs` 总长建议 ≤ 4096B（浏览器实现差异，取保守值）。

| 组成 | 估算 |
|---|---|
| cookie 名 `gsession` | 8B |
| `=` | 1B |
| 加密 + base64 后的 payload | `base64.StdEncoding.EncodedLen(len(json))` ≈ 4/3 × JSON |
| 属性 `; Path=/; Expires=…; HttpOnly; SameSite=Lax`（`Secure` 可选） | ≈ 80–120B |
| 浏览器/代理余量 | 256B |

`estimateOAuth2SessionCookieBytes` = 名称 + 1 + base64(加密 JSON，按本服务写入的 OAuth2 键估算) + 256B。
超过 `max_bytes`（默认 3584）时按顺序裁剪：

1. flows 只留最新 1 条（`pruneOAuth2Flows` 已有 8 条 / 1536B 上限）；
2. 用户 JSON 只留 `{id, username}`（丢弃 email/nickname/avatar，这些字段只用于展示）；
3. 打 warning：`auth.oauth2.metric name=oauth2_session_trimmed_total value=1 host=… max_bytes=… estimated_bytes=…`。

flow cookie 自身预算：最多 8 条、序列化 ≤ 1536B、单条 redirect ≤ 200B；超限裁剪最旧的。
`redirect` 只接受同源相对路径（`/` 开头、非 `//`、无反斜杠/换行），否则回退 `/`，防开放重定向。

## 5. 实现落点与函数签名

`core/service/auth_oauth2_loop_breaker.go`（新）：

```go
const sessOAuth2Bounce = "ingress_oauth2_bounce"
const OAuth2AuthLoopHeader = "X-Ingress-Auth-Loop"

type OAuth2LoopBreakerError struct { Count int; Window time.Duration }
func (e *OAuth2LoopBreakerError) Error() string
func oauth2LoopBreakerSettings(cfg *OAuth2Auth) (enabled bool, maxRedirects int, window time.Duration)
func (s *Service) checkOAuth2LoopBreaker(ctx *zoox.Context, cfg *OAuth2Auth) error
func clearOAuth2LoopBreaker(ctx *zoox.Context)
```

`core/service/auth_oauth2_flow_cookie.go`（新）：

```go
const oauth2FlowCookie = "ingress_oauth2_flow"
const oauth2FlowCookieMaxAge = 300
func oauth2FlowCookieEnabled(cfg *OAuth2Auth) bool
func saveOAuth2FlowFor(ctx *zoox.Context, cfg *OAuth2Auth, state, redirectURL string)
func writeOAuth2FlowCookie(ctx *zoox.Context, flows []oauth2Flow)
func readOAuth2FlowCookie(ctx *zoox.Context) []oauth2Flow
func readOAuth2FlowsFromCookieOrSession(ctx *zoox.Context, cfg *OAuth2Auth) ([]oauth2Flow, bool)
func estimateOAuth2SessionCookieBytes(ctx *zoox.Context) int
func enforceOAuth2SessionCookieBudget(ctx *zoox.Context, cfg *OAuth2Auth)
```

`core/service/auth_oauth2.go`：`ValidateOAuth2` 在第三步开头调用 `checkOAuth2LoopBreaker`（先于
`newOAuth2Client`/r1. 分支）；`completeOAuth2Login` 清计数；`recoverOAuth2StaleState` 清 flow cookie；
`lookupOAuth2Flow`/`takeOAuth2Flow` 先读 flow cookie 再读 session（兼容旧 flows）。

`core/build.go`：`errors.As(err, &loopErr)` → `ctx.SetHeader(OAuth2AuthLoopHeader, "1")` +
`c.writeOAuth2LoopBreakerPage(...)`，返回 `(false, true, nil)`（请求已处理，不再走后面逻辑）。

`core/auth_loop_page.go`（新）：复用 `applySecurityHeaders` / `requestPrefersJSON` /
`ingressErrorPageHTML` / `ingressErrorPageJSON`，标题「SSO 登录未能建立会话」，副标题含熔断与清除 cookie 指引。

`core/service/auth_oauth2_metrics.go`（新）：`OAuth2Metrics` 六个 `uint64` json 字段 +
`GetOAuth2Metrics()`；`core/admin/service/metrics.go` 的 `OverviewMetrics` 增
`AuthOAuth2 *coresvc.OAuth2Metrics`，`Overview()`/`OverviewWithRange()` 附加快照。

## 6. 测试计划

- `core/service/auth_oauth2_loop_breaker_test.go`：阈值触发（3×302 → 401 错误）、窗口过期重置、回调成功清零、显式 disable；
- `core/service/auth_oauth2_flow_cookie_test.go`：flow cookie 往返、8 条裁剪、`flow_cookie:false` 回退 session、开放重定向拒绝；
- `core/service/auth_oauth2_session_budget_test.go`：超预算裁剪 flows/user、未超预算不动、估算随内容增长；
- `core/build_auth_loop_test.go`：端到端 401 + `X-Ingress-Auth-Loop:1` + 文案，retry 入口同样熔断。

## 7. 风险与回滚

- **误伤**：正常登录 1 次跳转，阈值 3 不会触发；若某部署有多轮合法跳转（如自定义 redirect_url 多次），
  可调大 `max_redirects` 或 `enabled: false` 立即回滚（配置热加载）。
- **flow cookie 被禁**：`flow_cookie: false` 回退旧 session 行为，兼容滚动升级。
- **多副本**：仍要求各副本共享 `secret_key`；熔断计数在 cookie 内，天然各副本一致。
- **指标**：进程级、重启归零，只用于发现趋势，不作为持久审计。
