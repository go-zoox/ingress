> 后续：v1.26.2 重设计见 `0007-auth-oauth2-loop-recovery`（仅导航计数、两阶段恢复、回调重新登录）。

# tasks: 0006-auth-oauth2-loop-breaker

> 状态：实现与自测完成，发布中（v1.26.1）。`[x]` 已完成，验证方式见文末。

## 1. 规格

- [x] `proposal.md`：事故复盘、r1. 为什么没兜住、做什么/不做什么、影响面、验收
- [x] `design.md`：状态机、阈值依据、配置项、cookie 体积预算、与 r1. 重试关系、实现落点、风险
- [x] `specs/authentication/spec.md`：Requirement 增量（ADDED / MODIFIED）

## 2. 后端

- [x] `core/service/service.go`：`OAuth2Auth` 增 `LoopBreaker` / `Cookies`；`OAuth2LoopBreaker` / `OAuth2Cookies` 结构体
- [x] `core/service/auth_oauth2_loop_breaker.go`：会话 `{count, first_ts}`、默认 3/60s、`OAuth2LoopBreakerError`、`X-Ingress-Auth-Loop`
- [x] `core/service/auth_oauth2.go`：跳转前熔断判定（先于 r1.，retry 也计数）、回调成功/已登录时清零；flow cookie 优先、session 兼容
- [x] `core/service/auth_oauth2_flow_cookie.go`：`ingress_oauth2_flow` 编解码、HttpOnly/Secure(https)/Lax/300s、8 条/1536B、redirect 同源校验
- [x] `core/service/auth_oauth2_flow_cookie.go`：session 体积估算与裁剪（flows→1、user→id/username）+ warning
- [x] `core/service/auth_oauth2_metrics.go`：六个原子计数 + `GetOAuth2Metrics()`，关键路径打 `auth.oauth2.metric` 结构化日志
- [x] `core/service/auth_oidc.go`：OIDC 会话流复制 `LoopBreaker` / `Cookies`
- [x] `core/build.go` + `core/auth_loop_page.go`：熔断时 401 错误页 + `X-Ingress-Auth-Loop: 1`，不再 302
- [x] `core/validate_auth_ratelimit.go`：`max_redirects<0` / `window_seconds<0` / `0<max_bytes<1024` 拒绝
- [x] `core/admin/service/metrics.go`：`/api/v1/metrics/overview` 增 `auth_oauth2` 字段

## 3. 测试

- [x] `core/service/auth_oauth2_loop_breaker_test.go`：阈值（3×302→401）、窗口过期重置、回调成功清零、disable
- [x] `core/service/auth_oauth2_flow_cookie_test.go`：往返、8 条裁剪、`flow_cookie:false` 回退、开放重定向拒绝
- [x] `core/service/auth_oauth2_session_budget_test.go`：超限裁剪、未超限不动、估算增长
- [x] `core/build_auth_loop_test.go`：401 + `X-Ingress-Auth-Loop: 1` + 熔断文案；`/?_ingress_oauth2_retry=1` 同样熔断
- [x] `go build ./...`、`go test ./core/...` 通过

## 4. 文档

- [x] `docs/guide/authentication.md`：「SSO 循环熔断与排障」（默认阈值、cookie 名、指标名、日志判断、处置）
- [x] `AGENTS.md`：OAuth2 循环熔断 notes（默认值、cookie、指标、日志、与 r1. 关系）

## 5. 发布

- [x] `version.go` → `1.26.1`
- [x] conventional commit（`feat(auth): 熔断 OAuth2 授权重定向循环，发布 v1.26.1`，`3fcba12`）
- [x] push master；`git tag -a v1.26.1`（tag 对象 `90031ff`）并 push，触发 goreleaser
- [x] `git ls-remote --tags origin v1.26.1` 可见；GitHub Actions release / Release Docker Image / Deploy Docs
  workflow 均已触发（2026-12-08T06:29Z）

> 注：v1.26.1 已发布；随后因线上误报/死页问题，由 `0007-auth-oauth2-loop-recovery` 重设计并取代。

## 验证记录

- 单测：`go test ./core/... -run 'TestOAuth2|TestBuild_OAuth2|TestBuild_Auth'` 与全量 `go test ./core/...`（见交付报告）。
- 熔断语义：第 `max_redirects` 次允许跳转，第 `max_redirects+1` 次返回 401；窗口过期从 1 重新计数。
