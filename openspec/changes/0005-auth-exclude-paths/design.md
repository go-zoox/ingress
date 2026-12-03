# design: 0005-auth-exclude-paths

> 结论先行：**不新增认证类型、不改路由匹配**。在 `auth` 上增加一个**有序的路径豁免列表**，在认证判定点前求值；命中则整段认证（OAuth2/OIDC session 流 + `ValidateAuth`）跳过，日志加 `auth_skip=1`。
> 配置默认认证、显式豁免，是 fail-safe；与现有「拆 path backend + auth.enabled:false」的 fail-open workaround 相反。

## 1. 决策记录

| 决策 | 选择 | 理由 |
|---|---|---|
| 配置形态 | `auth.exclude_paths` 有序列表 | 认证是 backend 属性；豁免天然属于同一份 auth 配置，跟随 rule/path backend，无需复制 headers/rewrite |
| 匹配类型 | 字符串简写 + `match_type: auto/exact/prefix/regex` | 覆盖 css/js 前缀、探活精确、webhook 正则；auto 让常见写法零心智 |
| 语义范围 | **只跳过认证** | 安全能力（ban / 限流 / WAF / maintenance）不应因为公开路径而关闭 |
| 反向控制 | 不做 `action: require` | 单一豁免已覆盖需求，避免语义膨胀；后续可扩展 |
| 求值位置 | 路由匹配之后、认证之前 | 复用已选中的 backend；与 ban/限流/WAF/维护模式顺序保持一致 |
| 非规范路径 | fail-closed，不豁免 | 防上游 normalize 绕过（`/assets/../admin` → `/admin`） |
| 默认 | 空列表 = 不改变行为 | 向后兼容 |

## 2. 配置形态与语义

### 2.1 YAML

```yaml
auth:
  type: oauth2
  oauth2: { provider: github, client_id: ..., client_secret: ... }
  exclude_paths:
    - /healthz
    - /assets/
    - /static/*
    - ^/api/v1/webhook/.*$
    - match: /login/callback
      match_type: exact
```

- `AuthExcludePath`：`Match string config:"match"`、`MatchType string config:"match_type"`；
- 自定义 `UnmarshalYAML` 支持 scalar（字符串）与 mapping（`match` / `match_type`）；
- 条目在加载时编译进 `Auth.CompiledExcludePaths`（`config:"-"`）。

### 2.2 auto 推断（与原型、cache paths 对齐）

| 输入 | 推断 |
|---|---|
| 含 `( ) [ ] ^ $ | + ? \` 任一 | `regex` |
| 结尾 `/` | `prefix` |
| 结尾 `*` | `prefix`（去掉 `*`） |
| 其他 | `exact` |

- 注意 `*` **不是**正则元字符，仅作为结尾通配前缀；`/assets/*.css` 这类写法会被当成 prefix（`/assets/*.css` 字面前缀，不命中），需要正则时写 `^/assets/.*\.css$`；
- 正则编译失败 → 加载/校验报错。

### 2.3 匹配

- 只匹配 `ctx.Path`（不含 query），大小写敏感；
- `exact`：`path == match`；
- `prefix`：`strings.HasPrefix(path, prefix)`；
- `regex`：`re.MatchString(path)`；
- 列表按顺序，首个命中即跳过认证。

### 2.4 语义表

| 请求 | 配置 | 结果 |
|---|---|---|
| `/healthz` | 无凭证 | 放行（跳过 session + ValidateAuth） |
| `/admin` | 无凭证 | 401 / OAuth2 302（原行为） |
| `/healthz` | 运行期 ban 命中 | 403（ban 在认证前） |
| `/healthz` | WAF 签名命中 | 按 WAF action（认证前） |
| `/healthz` | 限流超限 | 429（认证前） |
| `/healthz` | 维护模式命中 | 503（认证前） |
| `/assets/app.css` | 无凭证 | 放行；不注入 Connect JWT headers |
| `//healthz`、`/assets/../admin`、`/a%2f../admin` | 模式命中 | 不豁免，继续认证 |

## 3. 非规范路径守卫（安全关键）

`isCanonicalAuthExcludePath(path)` 与 WAF 的 `isCanonicalRequestPath` 保持一致：

- 必须以 `/` 开头；
- 不含 `\`、NUL；
- 不含 `//`；
- 不含 `%2e` / `%2f` / `%5c`（大小写不敏感）；
- 路径段不含 `.` / `..`。

不满足 → 不豁免（继续认证），不报错（避免扫描器把每个畸形请求变成 500）。

## 4. 实现落点与函数签名

### 4.1 `core/service/auth_exclude.go`

```go
type AuthExcludePath struct {
    Match     string `config:"match"`
    MatchType string `config:"match_type"`
}
func (p *AuthExcludePath) UnmarshalYAML(value *yaml.Node) error

type AuthExcludePathCompiled struct {
    MatchType string   // exact | prefix | regex
    Match     string
    Exact     string
    Prefix    string
    Re        *regexp.Regexp
    MatchAll  bool
}

// Auth 上新增：
// ExcludePaths []AuthExcludePath `config:"exclude_paths"`
// CompiledExcludePaths []AuthExcludePathCompiled `config:"-"`

func (a *Auth) EffectiveExcludePaths() []AuthExcludePath
func (a *Auth) CallbackPaths() []string   // 默认 + oauth2/oidc redirect_url 的 path
```

### 4.2 `core/auth_exclude.go`

```go
func effectiveAuthExcludeMatchType(declared, match string) string
func compileAuthExcludePaths(auth *service.Auth) error     // 含全部校验
func compileAllAuthExcludePaths(cfg *Config) error         // prepare 遍历 rule + paths
func authExcludePathMatches(auth *service.Auth, path string) bool
func isCanonicalAuthExcludePath(path string) bool
func authExcludeMatchAll(mt, match string, re *regexp.Regexp) bool
```

- `compileAuthExcludePaths` 做：空条目、未知 match_type、正则编译、回调冲突、全匹配、重复；
- `authExcludePathMatches` 先 canonical 守卫，再按顺序匹配。

### 4.3 `core/build.go` 接入

```go
authEnabled := serviceIns.Auth.IsEnabled()
authSkip := authEnabled && authExcludePathMatches(&serviceIns.Auth, path)
if authEnabled && !authSkip {
    // 原 OAuth2 / OIDC session 流，含 Connect JWT 注入
}
if !authSkip {
    // 原 ValidateAuth（内部对 disabled 仍直接返回 nil）
}
```

- skip 变量同时用于两处 service 访问日志：HTTP cache hit 与上游响应 → `AuthSkip: authSkip`；
- 只在 `authEnabled && skip` 时为 true（未启用认证不标记）。

### 4.4 校验矩阵（`validateServiceAuth`）

| 配置 | 结果 |
|---|---|
| `exclude_paths` 为空 | 不校验，行为不变 |
| `auth.enabled: false` / `type: ""` + 非空 exclude | error：静默 no-op |
| 空条目 / 空 match | error |
| `match_type` 非 auto/exact/prefix/regex | error |
| regex 编译失败 | error |
| 条目命中回调 path（含尾 `/` 变体） | error：会断开登录 |
| prefix `/` 或正则匹配所有探测路径 | error：等于关闭认证 |
| 重复（同类型 + 同 match） | error |

### 4.5 访问日志

- `accessLogMeta` 增 `AuthSkip bool`；`buildAccessLogExtraFields` 仅在 true 时追加 `auth_skip=1`（与 `ip_allow_bypass=1` 同风格）。

## 5. Admin 映射

- `BackendForm` 增 `auth_exclude_paths: AuthExcludePathForm[]`（`{match, match_type}`）；
- `authToForm` 读 `service.auth.exclude_paths`（字符串 → `match_type: auto`；mapping → 原值）；
- `buildAuth` 写回：`auto` 或空类型写字符串简写，显式类型写 `{match, match_type}`；空列表删除键；
- `AuthFormFields.tsx` 在认证类型存在时展示列表编辑器；校验与试算走纯函数（`lib/authExcludePaths.ts`）便于 vitest；
- 路由列表认证列追加 `· 免认证 N`；路由详情 `auth.exclude_paths` / `exclude_count` 展示列表。

## 6. 测试计划

### Go 单元 / 集成

- `core/auth_exclude_test.go`：auto 推断、编译、顺序命中、exact/prefix/regex、canonical 拒绝、全匹配、回调冲突、重复、YAML scalar/mapping。
- `core/auth_exclude_validate_test.go`：validate 矩阵（禁用 + exclude、空条目、非法正则、回调、全匹配、重复）。
- `core/auth_exclude_build_test.go`：basic auth 服务上 `/healthz` 200、`/admin` 401、`auth_skip=1` 仅真实跳过；OAuth2 服务上免认证路径不 302；ban / 限流仍拦截；非规范路径仍 401。

### 端到端

- 真实 `ingress run` 进程 + 上游 httptest/本地 http server + curl：
  - 无凭证访问 `/healthz` 200、`/admin` 401；
  - `//healthz` 401；
  - 访问日志出现 `auth_skip=1`；
  - `ingress validate` 对冲突配置报错。

### Admin Web

- `pnpm test`：`configEntities.authExcludePaths.test.ts`（读写 round-trip、auto 简写、空列表清理、保留其他 auth 键）、`authExcludePaths.test.ts`（推断、校验、匹配）。
- `pnpm run build`。

## 7. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 用户写 `^/healthz` 误以为精确 → `/healthz-admin` 也免认证 | auto 下 `^` 会推断为 regex；UI 显示推断类型；文案提示精确用 `$` 或 `match_type: exact` |
| 回调路径被豁免导致登录死循环 | 校验直接拒绝，并提示删除该条 |
| 全匹配规则等于关闭认证 | 校验拒绝 prefix `/` 与全匹配正则；UI 红色提示 |
| 非规范路径绕过 | canonical 守卫，fail-closed |
| 免认证路径被误当「全局公开」 | 豁免仅作用于该 backend；同一 Host 的其他 rule/path 不受影响 |
| 多副本配置不一致 | 与现有配置一致：随 `ingress.yaml` 发布与 reload；无运行期状态 |
