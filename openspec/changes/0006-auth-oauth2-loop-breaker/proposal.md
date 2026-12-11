> **已被 0007-auth-oauth2-loop-recovery 取代（2026-12-11）**：v1.26.2 把熔断改为「仅统计顶层导航 + 首次自动恢复重试 + 再失败才报页」，并把回调缺参/过期改为重新登录。本文档保留为 v1.26.1 的历史设计与事故记录。

# change: 0006-auth-oauth2-loop-breaker（OAuth2 授权循环熔断）

## 为什么

2026-12-08 线上事故：4 个自建 ingress 控制台（`ingress.ys.zcorky.com` / `ingress.yss.yestargroup.com` /
`idp-office-dsh.ys.zcorky.com` / `inlets-admin.ys.zcorky.com`）作为 OAuth2 客户端接 doreamon 登录。
某浏览器上跑了 **42 小时**的 SSO 死循环：

```
GET <console>/                                          → 302 login.zcorky.com/v2/authorize?...&state=…
login.zcorky.com 静默 SSO 放行                           → 302 <console>/oauth2/callback?code&state
GET <console>/oauth2/callback?code&state                → 这一跳从未被处理（回调没进 ingress）
GET <console>/                                          → 302 …（state 每次全新，下一轮）
```

实测 10 分钟内 493 次 authorize（≈49/分）、`/oauth2/callback` **0 次**、`/v2/login` 0 次、state 每次全新；
doreamon 侧 6 小时产生 3172 个授权码只有 1 个被消费。干净 cookie 下用 curl 走同一链路能正常登录成功，
说明 OAuth2 实现本身没坏——问题是**没有任何「授权跳转循环」熔断**。

v1.22.1 已经做过一次修复：state 找不到时清掉坏 session、跳 `/?_ingress_oauth2_retry=1` 并带 `r1.` 前缀
做「一次性重试」。但这次事故说明它**兜不住**：r1. 重试的前提是 **回调这一跳被 ingress 处理**（才能在
callback 里发现 state 丢失并触发重试）；而事故里回调根本没被处理——ingress 连 `/oauth2/callback` 的请求都
没见过，重试链从未建立。于是每一轮都是「新的 authorize → 新 state → 浏览器丢弃/没带上 session → 回调缺失 →
回到 /」，r1. 完全没有机会执行。

任何让回调完不成的因素都会变成无限 302：cookie 过大被浏览器丢弃、多副本 `secret_key` 不一致、
回调被网关/路由吃掉、浏览器扩展打断导航、用户中途清 cookie 等。同时 state/flow 存在 client-side 加密
cookie（gsession）里，体积/一致性脆弱；缺指标导致 42 小时无人发现。

## 做什么

### 1. 授权循环熔断（`auth.oauth2.loop_breaker`）

未登录访问受保护路径、**即将 302 去登录页之前**，在会话里累计 `{count, first_ts}`（会话键
`ingress_oauth2_bounce`）。同一会话在 `window_seconds`（默认 60）内累计达到 `max_redirects`
（默认 3）次仍未登录成功 → **停止重定向**，返回 401 HTML 错误页（复用现有 error_pages 机制），
响应头加 `X-Ingress-Auth-Loop: 1`，页面文案说明「SSO 未能建立会话（OAuth2 授权循环已熔断），
请清除本站 cookie 后重试或联系管理员」。

```yaml
auth:
  type: oauth2
  oauth2:
    provider: doreamon
    loop_breaker:
      enabled: true        # 默认 true，显式 false 才关闭
      max_redirects: 3     # 默认 3
      window_seconds: 60   # 默认 60
```

- **阈值取值依据**：正常用户一次登录最多 1 次跳转（`/` → authorize）；SSO 失败时留 2 次重试余量
  （用户刷新 / 重新点登录），所以 `max_redirects=3`、窗口 60s。正常用户永远不会触发；
  触发即代表「浏览器已经连续 4 次被送去登录却没建立会话」，基本可判定为循环。
- **熔断判断先于 r1. 一次性重试**：retry 与普通跳转走同一入口、同样计入 bounce；否则循环可以借
  `/?_ingress_oauth2_retry=1` 绕过熔断。r1. 重试仍然保留，只是在计数达阈值后不再放行。
- **覆盖所有未登录跳转入口**：受保护页面、被拦截后需要登录的静态资源、`/?_ingress_oauth2_retry=1`
  重试入口、OAuth2 回调后回到 `/` 的下一轮，全部经过同一个 `ValidateOAuth2` 判定点，因此都被计数/熔断。
- 回调成功（`completeOAuth2Login`）、发现已有登录会话、显式退出时清零计数。

### 2. flow 状态外置 + session 体积护栏（`auth.oauth2.cookies`）

- `state → originalURL` 的 flow 表移入独立小 cookie `ingress_oauth2_flow`：
  HttpOnly、Secure（仅 https）、SameSite=Lax、TTL ≤ 300s、最多 8 条、序列化 ≤ 1536B；
- 回调先读 flow cookie，再兼容读旧 session 里的 `ingress_oauth2_flows`（平滑升级/滚动发布）；
- 写入 session 前估算 cookie 编码体积（base64(加密 JSON)），超过 `max_bytes`（默认 3584）则裁剪：
  flows 只留最新 1 条、用户 JSON 只留 `id/username`，并打 warning（`auth.oauth2.metric
  name=oauth2_session_trimmed_total`）。

```yaml
auth:
  type: oauth2
  oauth2:
    cookies:
      flow_cookie: true    # 默认 true
      max_bytes: 3584      # 默认 3584（4096 - 名称/属性/余量）
```

### 3. 指标

进程级原子计数，暴露到管理端 `/api/v1/metrics/overview` 的新字段 `auth_oauth2`：

- `oauth2_authorize_redirect_total`
- `oauth2_callback_ok_total`
- `oauth2_callback_state_miss_total`
- `oauth2_exchange_failure_total`
- `oauth2_loop_breaker_total`
- `oauth2_session_trimmed_total`

同时每次关键事件打结构化日志 `auth.oauth2.metric name=<metric> value=1 …`，即使不接指标也能 grep。

### 4. 不做

- 不改 OAuth2/OIDC 协议本身、不改 doreamon 登录端；
- 不改 error_pages 的配置格式（只是多一个内置 401 文案来源）；
- 不把 session 从 client-side cookie 换成服务端存储（体积/多副本一致性是后续独立议题）；
- 不改 release workflow；
- 不做自动清理浏览器 cookie（安全边界：响应头 + 文案提示人工处理）。

## 影响面

- `core/service/auth_oauth2.go`：熔断检查/计数清零、flow cookie 读写、session 预算裁剪、指标埋点；
- `core/service/auth_oauth2_loop_breaker.go`（新）：会话计数、默认值、`OAuth2LoopBreakerError`、响应头常量；
- `core/service/auth_oauth2_flow_cookie.go`（新）：flow cookie 编解码、裁剪、体积估算；
- `core/service/auth_oauth2_metrics.go`（新）：原子计数与快照；
- `core/service/service.go`：`OAuth2Auth` 增 `LoopBreaker` / `Cookies`；
- `core/service/auth_oidc.go`：OIDC 会话流复用同一份 oauth2 配置（含新配置项）；
- `core/build.go`：识别 `OAuth2LoopBreakerError`，写 401 熔断页 + `X-Ingress-Auth-Loop`；
- `core/auth_loop_page.go`（新）：熔断错误页（复用 error_pages 渲染）；
- `core/validate_auth_ratelimit.go`：配置校验；
- `core/admin/service/metrics.go`：overview 增加 `auth_oauth2` 字段；
- 文档 `docs/guide/authentication.md`、`AGENTS.md`。

## 验收标准

- 不配置新项时默认启用熔断、默认阈值 3/60s；未触发熔断时正常链路（回调成功、r1. 重试、flow map）行为不变；
- 同一会话窗口内第 4 次未登录跳转返回 401 + `X-Ingress-Auth-Loop: 1`，页面含「熔断」文案，且不再 302；
- `/?_ingress_oauth2_retry=1` 同样计入并会被熔断；
- 窗口过期后计数重置；回调成功后计数清零；
- flow cookie 写入/读回/超 8 条裁剪通过单测；session 超限时 flows 裁到 1 条、user JSON 只留 id/username；
- `go build ./...`、`go test ./core/...` 全绿；
- `version.go` 升到 1.26.1，tag `v1.26.1` 推送并触发 goreleaser。
