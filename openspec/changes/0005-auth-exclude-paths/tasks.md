# tasks: 0005-auth-exclude-paths

> 状态：已实现并完成自测与发布（v1.26.0）。`[x]` 已完成，验证方式见文末。

## 1. 设计与原型

- [x] `proposal.md`：背景、配置示例、语义表、校验、Admin、不做什么、影响面、验收标准
- [x] `design.md`：决策记录、配置/匹配/非规范路径守卫、实现落点与函数签名、校验矩阵、测试计划、风险
- [x] `specs/authentication/spec.md`：Requirement 增量（ADDED / MODIFIED）
- [x] `prototypes/auth-exclude-paths/`：路由列表认证列、抽屉免认证路径编辑、试算、YAML 预览、发布 diff
- [x] 原型自测：`scripts/smoke.js` 逻辑用例 + `scripts/ui-smoke.mjs` 43 项 CDP 断言通过
- [x] 用户确认原型后进入实现

## 2. 后端

- [x] `core/service/auth_exclude.go`：`AuthExcludePath`（scalar / mapping 双形态）、`AuthExcludePathCompiled`、`Auth.ExcludePaths` + `CompiledExcludePaths`、`CallbackPaths`
- [x] `core/auth_exclude.go`：auto 推断、编译、匹配、canonical 守卫、全匹配检测、回调冲突、重复校验
- [x] `core/build.go`：认证前求值，skip 时同时跳过 session 流与 `ValidateAuth`；两处 service 访问日志写 `AuthSkip`
- [x] `core/validate.go`：`validateServiceAuth` 接入校验矩阵
- [x] `core/prepare.go`：`compileAllAuthExcludePaths`
- [x] `core/accesslog.go`：`accessLogMeta.AuthSkip`，仅 true 时输出 `auth_skip=1`
- [x] `core/admininspect.go` + `core/admin/handler/route_detail.go`：路由行 / 详情暴露 exclude 列表与条数

## 3. 测试（后端）

- [x] `core/auth_exclude_test.go`：推断 / 编译 / 匹配 / 顺序 / canonical / 全匹配 / 回调 / 重复 / YAML 双形态
- [x] `core/auth_exclude_validate_test.go`：校验矩阵
- [x] `core/auth_exclude_build_test.go`：basic 免认证非 401、其他 401、OAuth2 免认证不 302、WAF 仍拦截、非规范路径不豁免、`auth_skip=1`
- [x] `go test ./core/...` 通过

## 4. Admin Web

- [x] `lib/configEntities.ts`：`AuthExcludePathForm`、`auth_exclude_paths` 读写 / 清理、保留其他 auth 键
- [x] `lib/authExcludePaths.ts`：推断、编译、匹配、校验（与服务端同语义）
- [x] `components/config/AuthFormFields.tsx`：免认证路径列表编辑器 + 校验 + 试算
- [x] 路由列表认证列 / 路由详情展示条数与列表
- [x] `configEntities.authExcludePaths.test.ts` + `authExcludePaths.test.ts`；`pnpm test`、`pnpm run build` 通过

## 5. 文档与示例

- [x] `examples/authentication/exclude-paths.yaml` + `ingress validate` 通过
- [x] `docs/guide/authentication.md` / `docs/zh/guide/authentication.md`：免认证路径小节（语义、匹配、校验、日志）
- [x] `docs/guide/configuration.md` / `docs/zh/guide/configuration.md`：配置表补充
- [x] `AGENTS.md`：认证免认证路径小节
- [x] `docs/examples/` 嵌入示例（authentication 指南直接内联配置，未新增示例页）

## 6. 端到端

- [x] 真实 `ingress run` + 本地上游 + curl：免认证 200 / 其他 401 / OAuth2 302 / 非规范路径 401 / `auth_skip=1`
  - 2026-12-03 实测：`/healthz`、`/assets/app.css`、`/static/js/main.js`、`/api/v1/webhook/github` → 200；`/`、`/private`、`/assets` → 401；`//healthz`、`/a/../healthz` → 401；OAuth2 host `/healthz` 200、`/console` 302；访问日志 6 行 `auth_skip=1`，`/private` 无该字段
- [x] `ingress validate` 对冲突配置报错（`/oauth2/callback` → would exempt the authentication callback，exit 非 0）
- [x] 管理台进程起来后 API / 页面冒烟（`/api/v1/status` 200；`/api/v1/routes` 显示 `basic (1 users) · 免认证 4`；`/api/v1/routes/0/0` 返回 `auth.exclude_paths` / `exclude_count`）

## 7. 发布

- [x] `version.go` bump 到 `1.26.0`
- [x] 回归：`go test ./core/...`、`make -C core/admin web`、`pnpm test`
- [x] 提交 `feat(auth): support unauthenticated exclude paths`
- [x] tag `v1.26.0` 并推送（GitHub API，见仓库发布说明）
- [x] 校验 GitHub Release 产物（goreleaser：linux/darwin amd64/arm64）

## 验证方式

- Go：`go test ./core/...`（必要时 `GOPROXY=off`）
- Web：`make -C core/admin web`（pnpm install + tsc -b + vite build）、`cd core/admin/web && pnpm test`
- E2E：`go build -o /tmp/ingress ./cmd/ingress` + 本地 HTTP 上游 + curl 断言 + 访问日志 grep
