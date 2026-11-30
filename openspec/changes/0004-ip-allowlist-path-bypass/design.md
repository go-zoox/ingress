# design: 0004-ip-allowlist-path-bypass

> 结论先行：**不新增模块、不改路由匹配，把「公开路径」做成 WAF IP 阶段的一个豁免开关**。
> 配置落在 `rules[].waf.allow_bypass_paths`，命中路径只跳过 IP allow 判定；deny、攻击签名、运行期封禁、限流、维护模式、认证全部保持原样。

## 1. 配置形态与语义

### 1.1 YAML

```yaml
rules:
  - host: api.example.com
    backend:
      service: { name: api, port: 8080 }
    waf:
      enabled: true
      disable_builtin: true
      allow:
        - 10.0.0.0/8
        - 203.0.113.10
      allow_bypass_paths:
        - /healthz$        # 精确匹配（编译时自动加 ^）
        - /public/         # 前缀匹配（正则）
        - /callback        # 也会匹配 /callback/xxx，注意边界
      deny:
        - 203.0.113.66     # deny 优先，公开路径也不能绕过
```

- `allow_bypass_paths` 是 `[]string`，与 `deny` / `allow` 一样支持**全局基线 + 路由 patch**；
- patch 语义为**列表整体替换**（不追加），与 `allow` / `deny` 一致；场景 overlay 天然覆盖；
- 列表为空 / 不配置 = 未启用（默认行为完全不变）。

### 1.2 语义表

| 请求 | 配置 | 结果 |
|---|---|---|
| `/healthz` | IP 不在 `allow` | **放行**（跳过 IP allow） |
| `/healthz` | IP 命中 `deny` | **403**（deny 优先） |
| `/healthz` | 命中 WAF 攻击签名 | 按签名 action 处理（默认 403） |
| `/healthz` | IP 在运行期 ban 名单 | **403**（ban 独立于 WAF） |
| `/admin` | IP 不在 `allow` | **403**（原行为） |
| 任意路径 | IP 在 `allow` | 放行（原行为） |
| `//public/x`、`/public/../admin`、`/public\..\admin` | 即使正则命中 | **不豁免**（fail-closed，继续按 allow 拦截） |

- 豁免对象是**合并后的 allow**（全局 `waf.allow` + 路由 patch），所以「全局白名单 + 路由公开路径」组合可用；
- 执行顺序仍是 `deny → allow（可被路径豁免）→ signatures`；ban 在 WAF 之前；限流在 WAF 之前——均不变；
- v1 只看 path，不看 method / query。

### 1.3 路径匹配

- 与路由 `paths[]` 完全一致的语义：Go regex，编译时 `regexp.Compile("^" + p)`（参考 `core/compile.go:110`）；
- 列表按顺序匹配，首个命中即豁免；
- 用户必须写 `/healthz$` 才是精确匹配；`/public/` 是前缀；`/public/*` 在 Go 正则里不是通配符（UI/YAML 示例要明确提示）；
- `ctx.Path` 与路由使用同一个值（`core/build.go:78`），不引入第二套路径解码。

### 1.4 非规范路径守卫（安全关键）

上游（nginx / 应用）通常会把 `..`、`//`、反斜杠 normalize 掉。如果 ingress 对 `/public/../admin` 的原始 path 做正则匹配并豁免，而上游把它 normalize 成 `/admin`，白名单就被绕过了。

因此豁免前增加保守校验（`isCanonicalRequestPath`）：

1. 必须以 `/` 开头；
2. 不含反斜杠与 NUL；
3. 不含 `//`；
4. 不含 `.` / `..` 段（允许结尾单个 `/`，如 `/public/`）。

任一不满足 → **不豁免**，按正常 allow 判定走。非规范路径本身仍会被路由匹配（现状不变），只是拿不到豁免。

## 2. 决策记录

| 决策 | 选择 | 理由 |
|---|---|---|
| 配置位置 | `rules[].waf.allow_bypass_paths` | 复用 WAF per-route patch / 场景 overlay / 校验链路；不新增顶层模块 |
| 还是挂在 `paths[]` 上 | 不挂 | 同一份路径配置会出现「路由匹配」和「白名单豁免」两套语义，容易配错；且 host 级 backend 没有 paths[] 时也需要豁免 |
| 豁免范围 | 只跳过 IP allow | 用户定版：deny、签名、ban 是独立安全能力，不能因为路径公开而关闭 |
| 是否豁免全局 allow | 豁免合并后的 allow | 全局白名单 + 路由公开路径是真实用法；只豁免路由自己的 allow 会导致行为难解释 |
| 匹配语义 | Go regex + 自动 `^`，与路由一致 | 用户定版；与现有 `paths[]` 知识可迁移，避免再学一套 exact/prefix 规则 |
| 非规范路径 | fail-closed | 防止上游 normalize 绕过白名单 |
| method 维度 | v1 不做 | 真实需求以 health / callback / 静态资源为主；method 会显著增加匹配和 UI 复杂度 |

## 3. 实现设计

### 3.1 配置模型与 patch

- `core/rule/waf.go`：`WAF` 增加
  ```go
  // AllowBypassPaths lists Go regexps (^ auto-prepended) whose matching
  // requests skip the IP allow gate. deny / signatures / ban still apply.
  AllowBypassPaths []string `config:"allow_bypass_paths"`
  ```
- `core/waf/patch.go`：`MergePatch` 增加 `allow_bypass_paths` 分支（`strSlice` 整体替换，错误定位 `rules[i].waf.allow_bypass_paths`）。

### 3.2 编译

- `core/waf/compile.go`：
  - `Profile` 增加 `bypassAllowPaths []*regexp.Regexp`；
  - `compileProfile` 中编译每个 pattern（`regexp.Compile("^" + trimmed)`），空串跳过/报错；
  - `CompileIngress` 对**每个 merged 配置**（含 WAF disabled 的路由与 global fallback）都做一次 pattern 合法性校验，避免「WAF 关着时坏正则不报错、打开后启动失败」；
  - 编译错误信息带 `rules[i].waf.allow_bypass_paths[j]` 或 `waf.allow_bypass_paths[j]`。
- 注意：与 0001 的 `trusted_proxies` 类似，即使 WAF disabled 也校验全局配置（fail-fast），但**不改变** disabled 路由的现有行为。

### 3.3 执行

- `core/waf/eval.go`：`CheckRequest` 在 allow 判定处改为：
  ```go
  if len(p.allowNet) > 0 && !ipMatchesNets(cli, p.allowNet) {
      if p.allowBypassPath(path) {
          // 放行，但记录到 meta（见 3.4）
      } else {
          logHit(... "ip allow")
          return stop
      }
  }
  ```
  - `allowBypassPath` 内部先做 canonical 校验，再按顺序 `MatchString(path)`；
  - deny 在 allow 之前，天然优先；
  - `hostMatchesAllowList` 命中时直接返回，不进入该逻辑（现有行为）。
- 为兼容现有调用方，不直接改 `CheckRequest` 返回值；新增
  ```go
  type Result struct { Blocked bool; IPAllowBypass bool }
  func CheckRequestWithMeta(...) Result
  func CheckRequest(...) bool { return CheckRequestWithMeta(...).Blocked }
  ```
  `core/build.go:173` 改用 `CheckRequestWithMeta`，其余测试 / 调用保持原签名。
- 只有「本应被 allow 拦截、因路径豁免而放行」时 `IPAllowBypass=true`；IP 本来就在 allow 里时不算豁免。

### 3.4 可观测性

- `core/accesslog.go` 的 `accessLogMeta` 增加 `IPAllowBypass bool`，`formatAccessLog` 在 `waf_block=` 后追加 `ip_allow_bypass=1`（仅 true 时输出，避免改变存量日志行长度/测试）；
- 不写 WAF 事件；不新增独立日志行（健康检查流量大，逐条 WAF 日志会放大噪音）。

### 3.5 校验

- `core/validate.go` 的 `validateRuleWAFIPAllowlist`（当前 `:406`）扩展：
  - 路由 patch 含**非空** `allow_bypass_paths` 时，要求 merged `Enabled == true`；
  - 且要求合并后 `allow` 非空，否则报错 `"allow_bypass_paths is set but allow is empty ..."`（避免静默 no-op）；
  - 空列表视为未配置，不报错（方便 UI 保存空列表）。
- 正则合法性与空条目由 `CompileIngress` 统一报错（`ValidateConfig` 已调用，见 `core/validate.go:30`）。
- 全局 `waf.allow_bypass_paths` + 全局 allow 为空、但某路由 patch 补了 allow：**不报错**（合并后该路由 allow 非空）；global fallback 不强制要求 allow。

## 4. Admin 设计

### 4.1 表单模型

`core/admin/web/src/lib/configEntities.ts`：

- `IPAllowlistFormSlice`（当前 `:345`）增加 `waf_ip_bypass_paths: string[]`；
- `emptyIPAllowlistForm` 增加空数组；`ipAllowlistFromDoc` 读取 `waf.allow_bypass_paths`；
- `buildIPAllowlistWaf`（`:382`）在启用且有值时写入 `allow_bypass_paths`；
- 关闭白名单时清空 `allow_bypass_paths`；若 `waf` 无其他键则整体移除（沿用现有清理逻辑）。

### 4.2 组件与交互

`core/admin/web/src/components/config/IPAllowlistFormFields.tsx`：

- 在 allow / deny 之后新增「公开路径」区块：
  - `EditableStringList`（或同款 chips）编辑；
  - 每条做正则校验（`new RegExp('^' + p)` 近似，服务端 Go regex 为准），非法条目保存禁用；
  - 提示：自动 `^`、`$` 精确、`/public/` 前缀、不要写 `/public/*`；只跳过 IP allow，deny / 签名 / ban 仍生效；
  - 快捷插入 `/healthz$`、`/ready$`、`/public/`、`/callback$`；
  - 空 `allow` + 非空公开路径时显示警告并禁止保存（与后端校验一致）；
  - YAML 预览包含 `allow_bypass_paths`。
- 试算器增加 path 输入：
  - 输入 RemoteAddr / XFF / path → 展示「IP 不在白名单，但命中 `/healthz$` → 放行」；
  - 若同时命中 deny → 展示「公开路径不能绕过 deny」。
- `lib/ipAllowlist.ts` 增加纯函数（可单测）：`isValidBypassPattern`、`isCanonicalRequestPath`、`evaluateRequest`（deny → bypass → allow），与后端判定顺序保持一致。

### 4.3 列表 / 详情

- 路由列表「IP 白名单」列：有公开路径时追加 `公开 n` badge；
- 路由详情（`core/admininspect.go` `IPAllowlistSummary` 当前 `:12`）增加 `bypass_paths []string` / `bypass_count int`；
- `route_detail.go`（当前 `:260`）透传；
- 路由详情页展示公开路径列表；`RouteRow` 的 `ip_allowlist` 一并带上。

## 5. 测试计划

| 层 | 用例 |
|---|---|
| `core/waf` | pattern 编译；`^` 自动前缀；`$` 精确 / 前缀；首条命中；空列表不生效；非规范路径（`..` / `//` / 反斜杠）不豁免；disabled profile 仍校验坏正则 |
| `core`（build+httptest） | 名单外 IP `/healthz` 200、`/admin` 403；deny 在公开路径仍 403；ban 在公开路径仍 403；签名在公开路径仍拦截；全局 allow + 路由 bypass；`ip_allow_bypass=1` 只在「本应拦截但豁免」时出现 |
| `core/validate` | 非法正则 / 空条目 / `allow` 为空 / WAF 未启用 报错；空列表不报错；全局 bypass + 路由 allow 合法 |
| Admin Web | `configEntities` 序列化 / 保留其他 waf 键 / 关闭清理；`ipAllowlist` 纯函数表驱动；`pnpm test` / `pnpm build` |
| 示例 | `examples/ip-allowlist/public-paths.yaml` 通过 `ingress validate` |

## 6. 风险与取舍

- **正则误用**：用户写 `/public/*` 或漏 `$` 导致匹配范围与预期不符 → UI 提示 + 文档示例 + 快捷插入降低概率；不引入第二套 glob 语义。
- **日志体积**：不逐条打 WAF 日志，只在访问日志加字段，避免 health check 刷屏。
- **多一跳判断**：每个请求多扫一次 regex（通常 1–5 条），可忽略；列表很长时可后续编译成合并正则，v1 不做。
- **非规范路径 fail-closed** 会让少数合法但非规范的请求拿不到豁免（仍可走 allow / 认证），安全优先。
- **单副本无关**：纯请求路径判断，不涉及跨副本状态。

## 7. 未来扩展

- method 维度（`POST /callback` 才公开）；
- 路径组（在全局基线定义命名组，路由引用）；
- 与 scenarios 联动：灰度场景下只对灰度域名开放健康检查路径（现有 overlay 已可表达，无需额外开发）。
