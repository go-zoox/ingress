# WAF — spec delta（0004-ip-allowlist-path-bypass）

> 本文件是本次变更的 **Requirement 增量**。实现完成、验收通过后，把以下 Requirement 合入
> `openspec/specs/waf/spec.md`，并归档 change 目录。

## ADDED Requirements

### IP allowlist path bypass

系统 SHALL 支持在路由级 IP 白名单上配置「公开路径」，命中路径的请求跳过 IP allow 判定：

- 配置位置：`rules[].waf.allow_bypass_paths`（字符串数组，复用 WAF 的 per-route patch 机制；全局 `waf.allow_bypass_paths` 作为基线）；
- 列表按顺序匹配，首个命中即跳过 IP allow；空列表或不配置 ⇒ 不改变现有白名单行为；
- 仅跳过 IP **allow** 判定；`deny`、WAF 攻击签名、运行期封禁（`waf_ban`）、限流、维护模式、认证 SHALL 保持原样；
- `deny` SHALL 优先于路径豁免（命中 deny 的请求即使路径公开也返回 403）；
- 豁免对象 SHALL 是全局 `waf.allow` 与路由 `allow` 合并后的结果；
- 匹配语义 SHALL 与路由 `paths[]` 一致：Go regexp，编译时自动添加 `^`；非法正则 SHALL 在加载 / 校验阶段报错；
- 非规范请求路径（不以 `/` 开头，或包含 `\`、NUL、`//`、`.` / `..` 路径段）SHALL NOT 获得豁免（fail-closed，防止上游 normalize 绕过白名单）；
- `allow_bypass_paths` 非空但合并后 WAF 未启用，校验 SHALL 报错；合并后 `allow` 为空时校验 SHALL 报错（避免静默 no-op）；
- 只有「本应被 allow 拦截、因公开路径而放行」的请求 SHALL 在访问日志携带 `ip_allow_bypass=1`；IP 本身命中 allow 的请求不标记；
- 本功能 SHALL NOT 新增独立事件表；不写逐条 WAF 日志（避免健康检查流量放大日志）。

### Admin console for IP allowlist path bypass

管理后台 SHALL 提供公开路径的配置与展示：

- 路由编辑器「IP 白名单」区块 SHALL 提供公开路径列表：正则校验、`^` 自动前缀与 `$` 精确提示、`/public/*` 非法提示、快捷插入 `/healthz$` / `/ready$` / `/public/` / `/callback$`；
- 公开路径列表非空且 allow 为空时，保存 SHALL 被阻止并提示原因（与服务端校验一致）；
- 试算器 SHALL 支持输入请求 path，展示「IP 不在白名单，但命中公开路径 → 放行」，以及「命中 deny → 仍拦截」；
- 保存 SHALL 只写入受管键（`allow_bypass_paths` 及其他既有受管键），SHALL NOT 覆盖 YAML 中其他 `waf` 配置；关闭白名单时 SHALL 清理该键；
- 路由列表 SHALL 展示公开路径条数；路由详情 SHALL 展示公开路径列表与摘要。

## MODIFIED Requirements

### Route-level IP allowlist

在 0001 的 Requirement 基础上扩展：`allow` 判定 SHALL 可被 `allow_bypass_paths` 豁免，其余语义（`deny` 优先、都为空不限制、CIDR/IP 校验、WAF 启用要求、403 响应）保持不变。
