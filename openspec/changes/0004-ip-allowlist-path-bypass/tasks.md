# tasks: 0004-ip-allowlist-path-bypass

> 状态：实现完成（v1.24.0-dev），等待发布/归档。`[x]` 已完成，验证方式见文末。

## 1. 设计与原型

- [x] `proposal.md`：背景、配置示例、语义表、匹配规则、校验、Admin、可观测性、不做什么、影响面、验收标准
- [x] `design.md`：决策记录、配置/匹配/非规范路径守卫、实现落点与函数签名、Admin 映射、校验矩阵、测试计划、风险
- [x] `specs/waf/spec.md`：Requirement 增量（ADDED / MODIFIED）
- [x] `prototype/ip-allowlist-path-bypass.html`：路由列表徽标、抽屉「公开路径」编辑、试算（含 path）、YAML 预览、访问日志 `ip_allow_bypass=1` 示例
- [x] 原型自测：`?selftest=1` 26/26、CDP 交互 16/16、`node --check` 通过
- [x] 用户确认原型与设计后进入实现

## 2. 后端

- [x] `core/rule/waf.go`：新增 `AllowBypassPaths []string`（`config:"allow_bypass_paths"`）
- [x] `core/waf/patch.go`：`MergePatch` 支持 `allow_bypass_paths`（列表整体替换，错误定位到 `rules[i].waf.allow_bypass_paths`）
- [x] `core/waf/compile.go`：
  - [x] `Profile` 增加 `bypassAllow []*regexp.Regexp`
  - [x] `compileProfile` 编译（自动 `^`），空条目 / 非法正则报错（`compileAllowBypassPaths`）
  - [x] `CompileIngress` 对 global 与每条路由的 merged 配置都做合法性校验（含 WAF disabled 的路由，fail-fast）；WAF 启用时编译进 profile
- [x] `core/waf/eval.go`：
  - [x] `CheckRequestWithMeta` 返回 `{Blocked, IPAllowBypass}`；`CheckRequest` 保持原签名
  - [x] allow 判定处：`matchesAllowBypassPath(path)`（含 `isCanonicalRequestPath` 守卫）命中则跳过 allow
  - [x] deny 仍先执行；签名 / `allow_hosts` 行为不变
- [x] `core/build.go`：改用 `CheckRequestWithMeta`，把 `IPAllowBypass` 写入 WAF 拦截日志与 WAF 之后 6 处访问日志 meta
- [x] `core/accesslog.go`：`accessLogMeta` 增加 `IPAllowBypass`，仅 true 时输出 `ip_allow_bypass=1`
- [x] `core/validate.go`：`validateRuleWAFIPAllowlist` 扩展（非空 bypass + WAF 未启用报错；合并后 allow 为空报错；空列表不报错）

## 3. 测试

- [x] `core/waf/bypass_test.go`：`^` 自动前缀、`$` 精确、前缀匹配、非规范路径（`..` / `//` / `\` / 编码分隔符）不豁免、签名仍执行、null/empty profile、非法正则报错
- [x] `core/ip_allowlist_build_test.go`：名单外 IP `/healthz` 200、`/admin` 403、deny 优先、allow 内 IP 200、公开路径前缀、`ip_allow_bypass=1` 只在“本应拦截但豁免”时出现
- [x] `core/ip_allowlist_validate_test.go`：WAF 未启用、allow 为空、非法正则、空条目、空列表 no-op、继承全局 allow、global bypass 校验
- [x] `GOCACHE=/tmp/gocache-ingress go test ./core ./core/waf` 通过
- [x] `go build ./...` 通过

## 4. Admin Web

- [x] `lib/configEntities.ts`：`IPAllowlistFormSlice` 增 `waf_ip_bypass_paths`，读写 / 关闭清理 / 保留其他 waf 键
- [x] `lib/ipAllowlist.ts`：`isValidBypassPattern`、`bypassPathsValid`、`isCanonicalRequestPath`、`evaluateRequest`
- [x] `IPAllowlistFormFields.tsx`：公开路径 chips、正则校验与提示、快捷插入、allow 为空警告、YAML 预览、试算增加 path 与「公开路径放行」结果
- [x] 路由列表列 / 路由详情：公开条数徽标、摘要；`ip_allowlist.allow_bypass_paths` / `bypass_count`
- [x] `core/admininspect.go` + `core/admin/handler/route_detail.go` 透传 `allow_bypass_paths` / `bypass_count`
- [x] `pnpm test`（20 files / 215 tests）与 `pnpm run build` 通过

## 5. 文档与示例

- [x] `examples/ip-allowlist/allow-bypass-paths.yaml` + `ingress validate` 通过
- [x] `docs/guide/waf.md` / `docs/zh/guide/waf.md`：公开路径小节（语义、匹配、deny 优先、非规范路径、`ip_allow_bypass` 日志）
- [x] `docs/guide/configuration.md` / `docs/zh/guide/configuration.md`：配置表加 `allow_bypass_paths`
- [x] `docs/examples/ip-allowlist.md` / `docs/zh/examples/ip-allowlist.md`：嵌入新示例
- [x] `AGENTS.md`：Route-level IP allowlist 小节补充 `allow_bypass_paths`
- [ ] 发布后把 `specs/waf/spec.md` 合入 `openspec/specs/waf/spec.md` 并归档 change

## 6. 验收

- [x] 默认不变：不配置 `allow_bypass_paths` 时行为与 v1.23.3 一致（现有 WAF 测试全绿；日志字段仅 true 时追加）
- [x] 名单外 IP 访问公开路径 → 200，访问其他路径 → 403
- [x] deny / WAF 签名在公开路径仍然生效（`TestCheckRequestWithMeta_BypassStillRunsSignatures`、`DenyBeatsBypass`）
- [x] 运行期 ban 在公开路径仍生效：ban 检查位于 WAF 之前且不依赖 `waf.enabled`（结构保证，未新增 build 级用例）
- [x] `/public/../admin`、`//public/x`、编码分隔符不能获得豁免
- [x] 访问日志只有“本应拦截但豁免”的请求带 `ip_allow_bypass=1`
- [x] 非法正则 / allow 为空 / WAF 未启用配置在 validate 阶段报错
- [x] Admin 保存后发布，YAML 其余 `waf` 键不丢失（`configEntities.ipAllowlist.test.ts`）

## Verification

```bash
GOCACHE=/tmp/gocache-ingress go test ./core ./core/waf
GOCACHE=/tmp/gocache-ingress go run ./cmd/ingress validate -c examples/ip-allowlist/allow-bypass-paths.yaml
cd core/admin/web && pnpm test && pnpm run build
```

结果：Go 测试通过；示例 `config file(...) is valid`；Vitest 20 files / 215 tests passed；tsc -b + vite build 通过。
