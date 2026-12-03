# change: 0005-auth-exclude-paths（认证的免认证路径）

## 为什么

Ingress 目前只能按「整个 backend / 整条 path backend」决定是否开启认证。真实站点通常整站开启认证，但总有一批路径必须匿名可达：

- 回调类：支付回调、第三方 webhook、OAuth2/OIDC 自身的 callback；
- 探活类：LB / K8s 的 `/healthz`、`/readyz`；
- 静态资源：`/favicon.ico`、`/assets/*.css`、`/static/*.js`；
- 公开展示页：落地页、帮助页、公开 API。

现有 workaround 是把路径拆成多个 `paths[]`，各自配 `backend.service.auth.enabled: false`。它有三个问题：

1. **默认开放**：新加的 path backend 忘配 auth 就直接公开，是 fail-open；
2. **不继承**：path backend 不继承 rule backend，headers / rewrite / timeout / 缓存都要复制一遍；
3. **顺序敏感**：路径重叠时要靠手工排序保证命中正确。

需求：在认证配置里声明一组**免认证路径**，命中即跳过认证；其余路径照常认证。认证默认开启、豁免显式声明，是 fail-safe 的方向。

## 做什么

### 1. 配置：`auth.exclude_paths`

```yaml
rules:
  - host: www.example.com
    backend:
      service:
        name: web
        port: 8080
        auth:
          type: oauth2
          oauth2:
            provider: github
            client_id: ...
            client_secret: ...
          exclude_paths:
            - /healthz                 # 精确（auto）
            - /readyz
            - /favicon.ico
            - /assets/                 # 前缀（结尾 /）
            - /static/*                # 前缀（结尾 *）
            - ^/api/v1/webhook/.*$     # 正则（含正则元字符）
            - match: /login/callback   # 显式写法
              match_type: exact
```

- 条目支持**字符串简写**或 `{match, match_type}` 映射；
- `match_type` ∈ `auto`（默认）/ `exact` / `prefix` / `regex`；
- `auto` 推断：含正则元字符 `( ) [ ] ^ $ | + ? \` → `regex`；结尾 `/` 或 `*` → `prefix`；否则 `exact`；
- 列表**按顺序**匹配，首个命中即免认证；空列表 = 不改变现有行为；
- 配置位置与 `auth` 一致：`rules[].backend.service.auth` 与 `rules[].paths[].backend.service.auth`。

### 2. 语义：只跳过认证

| 请求 | 配置 | 结果 |
|---|---|---|
| `/healthz` | 无凭证 | **放行**（跳过 session 流 + 凭证校验） |
| `/admin` | 无凭证 | **401 / OAuth2 302**（原行为） |
| `/healthz` | IP 在运行期 ban 名单 | **403**（ban 在认证之前，不受豁免影响） |
| `/healthz` | 命中 WAF 签名 / 限流 | 按 WAF / 限流处理（不受豁免影响） |
| `/healthz` | 维护模式命中 | 503（不受豁免影响） |
| `/assets/app.css` | 无凭证 | 放行，且不注入 Connect JWT headers |
| `//healthz`、`/assets/../admin` | 即使模式命中 | **不豁免**（fail-closed），继续认证 |

- 执行顺序不变：ban → 限流 → WAF → maintenance → 路由 → **认证（可豁免）** → 上游；
- 只有真正「本应认证、因免认证路径而跳过」的请求才在访问日志追加 `auth_skip=1`；
- 不写独立事件表、不加响应头。

### 3. 校验（fail-fast，避免静默 no-op / 自锁）

- 空条目、未知 `match_type`、非法正则 → 报错；
- `auth` 未启用（`enabled: false`，或 `type` 为空）却配置 `exclude_paths` → 报错；
- 命中全路径的规则（prefix `/`，或等价 `^.*$`、`^/.*$` 正则）→ 报错（等于关闭认证）；
- 与认证回调路径冲突 → 报错：默认 `/oauth2/callback`、`oauth2.redirect_url` 的 path、`oidc.redirect_url` 的 path；否则回调被透传、登录链路断开；
- 重复条目（同 `match_type` + 同 `match`）→ 报错。

### 4. Admin

- 路由编辑器「认证授权」区块新增**免认证路径**列表：字符串或显式写法、匹配方式选择、`auto` 推断提示、上移/下移/删除；
- 与服务端一致的校验提示（回调冲突 / 全匹配 / 重复 / 认证未启用），有错误时阻止保存；
- 认证试算：输入 path 展示「免认证」或「需要认证」；
- 路由列表认证列与路由详情展示免认证条数 / 列表。

### 5. 不做什么

- 不做「强制认证路径」（`action: require`）——豁免是唯一形态，后续可扩展；
- 不做 method / query 维度匹配，只看 path；
- 不改路由匹配、不改 WAF / 限流 / 维护模式；
- 不支持按 `Host` 匹配（auth 本身已绑定 backend）。

## 影响面

- `core/service/service.go`：`Auth` 增 `ExcludePaths []AuthExcludePath` + 编译产物；
- `core/auth_exclude.go`（新）：编译、匹配、canonical 守卫、全匹配检测；
- `core/build.go`：认证分支前判定，skip 时同时跳过 session 流与 `ValidateAuth`；
- `core/validate.go`：`validateServiceAuth` 增加校验；
- `core/prepare.go`：`compileAllAuthExcludePaths`；
- `core/accesslog.go`：`accessLogMeta.AuthSkip`；
- `core/admininspect.go`、`core/admin/handler/route_detail.go`：管理台展示；
- `core/admin/web/src/lib/configEntities.ts`、`components/config/AuthFormFields.tsx`（+ 新 lib/组件）与前端测试；
- 文档 `docs/guide/authentication.md` / `docs/zh/guide/authentication.md`、`docs/guide/configuration.md`、示例、`AGENTS.md`。

## 验收标准

- 不配置 `exclude_paths` 时行为与 v1.25.0 完全一致；
- 免认证路径无凭证可访问；其他路径保持 401 / OAuth2 302；
- 免认证路径上 ban / 限流 / WAF / maintenance 仍生效；
- 非规范路径不豁免；
- 回调路径冲突、全匹配、重复、未启用配置均被 `ingress validate` 拒绝；
- 访问日志只在真实跳过时出现 `auth_skip=1`；
- 管理台可配置、校验、试算，路由列表与详情可见；
- 单元测试 + 端到端（真实进程 + curl）通过；`go test ./core/...`、`pnpm test`、`pnpm build` 通过。
