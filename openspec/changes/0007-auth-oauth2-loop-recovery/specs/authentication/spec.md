# authentication 规格增量（0007）

## ADDED

### Requirement: OAuth2 callback without a usable authorization must restart the login

`/oauth2/callback` 收到缺少 `code`/`state` 的请求、提供方错误回调（`?error=`）、或 `state` 在流程表中
找不到时，ingress 必须清理过期会话/流程 cookie 并重新发起登录（302 到提供方 authorize），不得返回 401 页面。

#### Scenario: missing code or state

- GIVEN 浏览器访问本应受保护的 `/oauth2/callback`（无 `code`、无 `state`）
- WHEN ingress 处理该请求
- THEN 返回 302 到提供方 authorize 地址
- AND 记录 `oauth2_callback_incomplete_total` 与 `auth.oauth2.callback_incomplete` 日志

#### Scenario: provider error callback

- GIVEN 提供方以 `?error=access_denied&state=…` 回调
- WHEN ingress 处理该请求
- THEN 返回 302 重新发起登录（清理流程 cookie）
- AND 日志 reason 为 `provider_error`

#### Scenario: stale state

- GIVEN 回调 `state` 在流程 cookie/session 中找不到
- WHEN ingress 处理该请求
- THEN 删除网关 session cookie 与流程 cookie，返回 302 重新发起登录
- AND 记录 `oauth2_callback_state_miss_total` 与 `auth.oauth2.login_restart`（reason=stale_state）

### Requirement: Loop breaker counts only top-level browser navigations

熔断计数器只统计顶层浏览器导航；子资源（favicon、JS/CSS/图片/字体/媒体）与 API/JSON 请求不得计数、
不得触发熔断。

#### Scenario: favicon and API requests

- GIVEN 未认证浏览器加载页面并请求 favicon 与 JSON API
- WHEN 这些请求经过 ingress 认证阶段
- THEN 返回 302 到提供方登录页（不消耗熔断预算）
- AND 熔断计数不增加

### Requirement: Loop breaker performs one automatic recovery before showing the page

熔断第一次触发时必须自动恢复（删除坏 session cookie、丢弃 flow cookie、写短时标记），并 302 回原页面
重试一次；仅当重试再次失败时才返回 401 错误页。

#### Scenario: first trip recovers

- GIVEN 同一浏览器在窗口内累计 `max_redirects+1` 次顶层导航
- WHEN 下一次未认证导航到达
- THEN 响应 302（`X-Ingress-Auth-Recover: 1`），Set-Cookie 删除 `gsession` 并写入 `ingress_oauth2_loop_trip`
- AND 计数器清零，`oauth2_loop_recovered_total` 增加

#### Scenario: retry fails then page

- GIVEN 自动恢复已发生（存在 `ingress_oauth2_loop_trip`）且同一浏览器再次累计触发
- WHEN 下一次未认证导航到达
- THEN 响应 401，带 `X-Ingress-Auth-Loop: 1` 且无 `Location`
- AND 页面文案说明已自动清理并重试一次仍未成功

## MODIFIED

### Requirement: OAuth2 loop breaker configuration

`auth.oauth2.loop_breaker` 默认值改为 `enabled: true`、`max_redirects: 6`、`window_seconds: 60`；
负数被配置校验拒绝；`enabled: false` 可关闭熔断。旧的 `/?_ingress_oauth2_retry=1` 与 `r1.` state 前缀
不再使用，遇到时无特殊语义。

### Requirement: OAuth2 session cookie hardening

沿用 0006：流程表迁移到 `ingress_oauth2_flow` cookie；session cookie 写入前按
`auth.oauth2.cookies.max_bytes`（默认 3584）估算并裁剪 flows/user；`flow_cookie: false` 可回退。
