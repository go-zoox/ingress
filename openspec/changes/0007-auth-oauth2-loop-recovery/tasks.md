# tasks: 0007-auth-oauth2-loop-recovery

> 状态：实现与自测完成。`[x]` 已完成，验证方式见文末。

## 1. 规格

- [x] `proposal.md`：用户反馈、v1.26.1 缺陷分层、做什么/不做什么、影响面、验收
- [x] `design.md`：状态机、cookie 设计、导航判定、阈值依据、与 r1. 关系、风险
- [x] `specs/authentication/spec.md`：Requirement 增量

## 2. 后端

- [x] `core/service/auth_oauth2_loop_breaker.go`：独立 `ingress_oauth2_bounce` cookie、`loop_trip` 标记、
      两阶段恢复、`X-Ingress-Auth-Recover` / `X-Ingress-Auth-Loop`、仅导航计数
- [x] `core/service/auth_oauth2.go`：`beginOAuth2Login` / `restartOAuth2Login` / `recoverOAuth2StaleState`；
      缺 code/state、provider error、stale state 均重新登录；删除 `r1.` / `_ingress_oauth2_retry`
- [x] `core/service/auth_oauth2_metrics.go`：`oauth2_loop_recovered_total`、`oauth2_callback_incomplete_total`、
      `oauth2_login_restart_total` + 结构化日志
- [x] `core/build.go`：`Recover` 分支 302 + `X-Ingress-Auth-Recover`；最终分支 401 + `X-Ingress-Auth-Loop`
- [x] `core/auth_loop_page.go`：恢复页文案（自动清理并重试一次后仍失败）
- [x] `core/service/auth_oidc.go` / `core/validate_auth_ratelimit.go` / `core/service/service.go`：默认值/注释/校验
- [x] `core/admin/service/metrics.go`：overview 暴露新指标
- [x] `version.go`：1.26.2

## 3. 测试

- [x] `core/service/auth_oauth2_loop_breaker_test.go`：恢复后仍失败才报页、子资源不计数、窗口过期、登录成功清零、禁用、导航判定
- [x] `core/service/auth_oauth2_session_test.go`：stale / 缺 code / provider error 重新登录；重复失败有界；自定义回调路径
- [x] `core/build_auth_loop_test.go`：完整两阶段 HTTP 行为（恢复 302 → 最终 401）
- [x] `core/build_test.go`：`TestBuild_OAuth2_Callback_StateMismatch_RestartsThenStops`、自定义回调路径、缺 code 场景
- [x] `core/service/auth_oauth2_flow_cookie_test.go` / `auth_oauth2_session_budget_test.go` 保持通过
- [x] `go test ./core/ ./core/service/ ./core/oauth2url/ ./core/waf/` 通过（`core/admin/service` 的
      `TestParseAdminConsoleAccessLog` 因仓库内 access.log 样本过期、geoip 只读测试因 root 权限失败，均为环境/时间相关，
      与本次变更无关）

## 4. 文档

- [x] `docs/guide/authentication.md`：回调重新登录、两阶段熔断、排障/指标、flow cookie
- [x] `docs/zh/guide/authentication.md`：同步
- [x] `AGENTS.md`：实现说明、运维口径、测试与文档索引

## 验证方式

```bash
GOPATH=/tmp/gopath GOCACHE=/tmp/gocache GOPROXY=off go test ./core/ ./core/service/ -count=1
GOPATH=/tmp/gopath GOCACHE=/tmp/gocache GOPROXY=off go build ./...
```
