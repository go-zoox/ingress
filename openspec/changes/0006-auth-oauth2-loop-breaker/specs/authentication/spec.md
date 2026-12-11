# authentication — spec delta（0006-auth-oauth2-loop-breaker）

> 本文件是本次变更的 **Requirement 增量**。实现完成、验收通过后，把以下 Requirement 合入
> `openspec/specs/authentication/spec.md`，并归档 change 目录。

## ADDED Requirements

### OAuth2 authorization loop breaker

系统 SHALL 在未登录请求即将被重定向到 OAuth2 登录页之前累计跳转次数，并在超过阈值时熔断：

- 计数 SHALL 存在浏览器会话中（键 `ingress_oauth2_bounce`，值 `{count, first_ts}`），跨请求累积、按 window 过期；
- 同一会话在 `auth.oauth2.loop_breaker.window_seconds`（默认 60）内累计达到
  `auth.oauth2.loop_breaker.max_redirects`（默认 3）次跳转后，下一次跳转 SHALL NOT 发生，改为返回
  HTTP 401 错误页，并带响应头 `X-Ingress-Auth-Loop: 1`；
- 熔断错误页 SHALL 复用现有 error_pages 机制（尊重 `error_pages` 覆盖与 `expose_details` 配置），
  文案 SHALL 说明「SSO 未能建立会话（OAuth2 授权循环已熔断），请清除本站 cookie 后重试或联系管理员」；
- 熔断判定 SHALL 覆盖所有未登录跳转入口（受保护页面、被拦截的静态资源、`/?_ingress_oauth2_retry=1`
  一次性重试入口、回调后回到 `/` 的下一轮），且 SHALL 先于 `r1.` 一次性重试执行；retry 跳转 SHALL 同样计入计数；
- 登录成功（`completeOAuth2Login`）、观察到已登录会话、显式退出时 SHALL 清零计数；
- `auth.oauth2.loop_breaker.enabled` 默认 `true`；显式 `false` 时 SHALL 恢复原行为（不计数、不熔断）；
- 未触发熔断时，OAuth2 正常链路（302 登录、回调换 token、r1. 重试、flow map 行为）SHALL 保持不变。

### OAuth2 flow cookie

系统 SHALL 支持把 `state → originalURL` 的 in-flight flow 表放入独立 cookie，避免撑大会话 cookie：

- 配置 `auth.oauth2.cookies.flow_cookie` 默认 `true`；启用时 flow 表 SHALL 写入 cookie
  `ingress_oauth2_flow` 并从会话中移除；`false` 时 SHALL 回退到会话内 flow 表（兼容旧行为）；
- flow cookie SHALL 为 `Path=/`、`HttpOnly`、`SameSite=Lax`、`Max-Age ≤ 300`，仅在 https 请求下加 `Secure`；
- flow 表 SHALL 最多 8 条、序列化后 ≤ 1536B，超出时保留最新条目；
- 回调 SHALL 优先读 flow cookie，其次读旧会话 flow 表（滚动升级兼容）；消费后 SHALL 从两处移除；
- cookie 中的 `redirect` SHALL 仅接受同源相对路径（`/` 开头、非 `//`、不含反斜杠/换行），否则回退 `/`。

### OAuth2 session cookie budget

系统 SHALL 在写会话后估算会话 cookie 体积并在超限时裁剪：

- 配置 `auth.oauth2.cookies.max_bytes` 默认 `3584`（4096 减去名称、属性与余量）；
- 估算 SHALL 基于 cookie 实际编码（base64(加密 JSON)）而非 JSON 字节数；
- 超限时 SHALL 先裁剪 flows 至最新 1 条，再裁剪用户 JSON 至仅 `id` / `username`；
- 每次裁剪 SHALL 打 warning（结构化日志 `auth.oauth2.metric name=oauth2_session_trimmed_total`）并计数。

### OAuth2 auth metrics

系统 SHALL 暴露以下进程级计数（管理端 metrics overview 的 `auth_oauth2` 字段，并以结构化日志
`auth.oauth2.metric name=<metric>` 输出）：

- `oauth2_authorize_redirect_total`：发起的授权跳转数；
- `oauth2_callback_ok_total`：回调成功建立会话数；
- `oauth2_callback_state_miss_total`：回调 state 丢失/不匹配数；
- `oauth2_exchange_failure_total`：回调换 token 失败数；
- `oauth2_loop_breaker_total`：熔断触发数；
- `oauth2_session_trimmed_total`：会话体积裁剪次数。

### OAuth2 loop breaker validation

加载与 `ingress validate` SHALL 拒绝：`loop_breaker.max_redirects < 0`、`loop_breaker.window_seconds < 0`、
`cookies.max_bytes < 0`，以及 `0 < cookies.max_bytes < 1024`（无法容纳最小身份 JSON 与 cookie 属性）。

## MODIFIED Requirements

### Service authentication

在既有 `backend.service.auth` OAuth2/OIDC 会话流基础上扩展：未登录跳转前 SHALL 先经过授权循环熔断判定；
未熔断时行为与之前完全一致（302 到 provider、回调处理、`r1.` 一次性重试、stale state 自愈）。OIDC 会话流
SHALL 复用 `auth.oauth2.loop_breaker` 与 `auth.oauth2.cookies` 配置。
