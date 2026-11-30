# change: 0004-ip-allowlist-path-bypass（IP 白名单的路径级豁免）

## 为什么

0001 的域名级 IP 白名单解决了「整个域名只允许内网 / 指定 IP」的问题，但真实域名里通常混着**必须匿名可达**的路径：

- 负载均衡 / K8s 的 health check（`/healthz`、`/ready`、`/live`）；
- 第三方回调（支付、OAuth、Webhook），来源 IP 不可枚举；
- 公开静态资源 / 落地页（`/public/`、`/assets/`）；
- 公开 API（`/api/public/`）。

当前只能二选一：要么把整个域名放开（等于白名单失效），要么把这些路径也挡在外面（健康检查失败、回调丢失）。手工把回调来源 IP 加进白名单既不稳定也不安全。

需求：**同一个域名，指定路径跳过 IP 白名单（公开），其余路径继续按白名单限制。**

## 做什么

### 1. 配置：`rules[].waf.allow_bypass_paths`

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
      allow_bypass_paths:      # 命中即跳过 IP allow 阶段
        - /healthz$            # 精确匹配（编译时自动加 ^）
        - /public/             # 前缀匹配（正则）
        - /callback            # 注意：也会匹配 /callback/xxx
```

- 字段挂在 WAF 上，per-route patch 语义与 `allow` / `deny` 一致（列表整体替换，不支持追加）；
- 全局 `waf.allow_bypass_paths` 可作为基线，路由 patch 覆盖；
- 空列表 = 未配置（默认行为不变）。

### 2. 语义：只豁免 IP allow，不豁免安全能力

| 请求 | 配置 | 结果 |
|---|---|---|
| `/healthz` | 客户端不在 `allow` | **放行**（跳过 allow 判定） |
| `/healthz` | 客户端命中 `deny` | **403**（deny 优先，不受豁免影响） |
| `/healthz` | 命中 WAF 签名 | 按签名 action 处理（默认 403） |
| `/healthz` | 客户端在运行期 ban 名单 | **403**（ban 独立于 WAF） |
| `/api/x` | 客户端不在 `allow` | **403**（原行为） |
| 任意路径 | 客户端在 `allow` | 放行（原行为） |
| `//public/x`、`/public/../admin` 等非规范路径 | 即使正则命中 | **不豁免**（fail-closed，保持白名单拦截） |

- 豁免对象是**合并后的 allow**（含全局 `waf.allow` 继承）；
- 其余路径判定顺序不变：deny → allow → 签名；ban 仍在 WAF 之前；
- 401/403 响应、error_pages、限流、maintenance、鉴权均不变。

### 3. 路径匹配：与路由 `paths[]` 一致

- 每项是 Go regex，编译时自动加 `^`，对 `ctx.Path` 做 `FindStringSubmatch`；
- 列表按顺序匹配，首个命中即豁免；
- 与路由路径一致，用户需要写 `/healthz$` 才是精确匹配，`/public/` 是前缀匹配；`/public/*` 在正则里不是通配符（文档明确提示）；
- v1 不考虑 method / query，只看 path。

### 4. 校验（避免“配了但不生效”或“看起来公开其实没公开”）

- 每个 pattern SHALL 能编译，失败信息带 `rules[i].waf.allow_bypass_paths[j]` 位置；
- 空字符串 / 纯空白条目报错；
- 配置了非空 `allow_bypass_paths`，但合并后 `allow` 为空 → 校验报错（否则是静默 no-op）；
- 配置了 `allow_bypass_paths` 但合并后 WAF 未启用 → 校验报错（沿用 0001 的 no-op 守卫）。

### 5. Admin 控制台

- 路由编辑器「IP 白名单」区块新增「公开路径」列表：正则校验、`^` 自动前缀提示、精确匹配 / 前缀匹配快捷插入、YAML 预览；
- 路由列表「IP 白名单」列展示 `n 条 · 公开 m 条`；
- 路由详情展示公开路径列表；
- 试算器增加 path 输入：输入 IP + path 后展示「IP 不在白名单但路径公开 → 放行」的判定依据。

### 6. 可观测性

- 豁免放行的请求在访问日志追加 `ip_allow_bypass=1`（仅当本应被 allow 拦截、因路径豁免而放行时）；
- WAF 日志输出 `phase=ip allow bypass path=...`，便于排查“为什么这个 IP 没被拦”；
- 不新增 WAF 事件表记录（豁免不是拦截事件）。

## 不做什么

- 不做 method 维度豁免（如只公开 `POST /callback`）；
- 不做「路径单独白名单」（不同路径不同 IP 名单）；
- 不在 `paths[]` 上打 `public: true` 标记（避免同一份路径配置出现两套匹配语义）；
- 不做 404 隐藏、不改 deny / 签名 / ban / 限流语义；
- 不做跨路由共享的命名路径组（后续可基于全局基线扩展）。

## 影响面

| 区域 | 文件 | 变化 |
|---|---|---|
| 配置模型 | `core/rule/waf.go` | 新增 `AllowBypassPaths []string` |
| patch | `core/waf/patch.go` | 解析 per-route `allow_bypass_paths` |
| 编译 | `core/waf/compile.go` | 编译路径正则，校验非空 / 可编译 |
| 执行 | `core/waf/eval.go` | allow 阶段前判断路径豁免（fail-closed） |
| 校验 | `core/validate.go` | no-op / 未启用 / 正则合法性 |
| Admin API | `core/admininspect.go`、`core/admin/handler/route_detail.go` | 摘要与详情 |
| Admin Web | `IPAllowlistFormFields.tsx`、`configEntities.ts`、列表 / 详情、试算 | 公开路径编辑与展示 |
| 文档 / 示例 | `docs/guide/waf.md`（EN/ZH）、`examples/ip-allowlist/`、`AGENTS.md` | 语义、示例、坑位 |

## 验收标准

1. 默认配置（无 `allow_bypass_paths`）行为与 v1.23.3 完全一致；
2. `allow` 限制下，名单外 IP 访问命中公开路径 → 200，访问其他路径 → 403；
3. deny / 签名 / ban 在公开路径上仍然生效；
4. 非规范路径（`..`、`//`、编码绕过）不会获得豁免；
5. 全局 `waf.allow` + 路由 `allow_bypass_paths` 组合正确；
6. 非法正则、空条目、合并后 allow 为空、WAF 未启用均在校验阶段报错；
7. Admin 保存只改受管键，保留 `waf` 下其他配置；YAML 预览与落盘一致；
8. `go test ./core/...`、`pnpm test`、`pnpm build` 通过；示例 `ingress validate` 通过。
