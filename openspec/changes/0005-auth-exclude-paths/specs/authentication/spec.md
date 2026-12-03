# authentication — spec delta（0005-auth-exclude-paths）

> 本文件是本次变更的 **Requirement 增量**。实现完成、验收通过后，把以下 Requirement 合入
> `openspec/specs/authentication/spec.md`，并归档 change 目录。

## ADDED Requirements

### Auth exclude paths

系统 SHALL 支持在认证配置上声明一组免认证路径，命中路径的请求跳过认证：

- 配置位置：`rules[].backend.service.auth.exclude_paths` 与 `rules[].paths[].backend.service.auth.exclude_paths`（字符串数组或 `{match, match_type}` 数组）；
- 列表 SHALL 按顺序匹配，首个命中即跳过认证；空列表或不配置 ⇒ 不改变现有认证行为；
- `match_type` SHALL 支持 `auto`（默认）、`exact`、`prefix`、`regex`；`auto` 推断规则：含正则元字符 `( ) [ ] ^ $ | + ? \` → `regex`，结尾 `/` 或 `*` → `prefix`，否则 `exact`；
- 匹配对象 SHALL 是请求 path（不含 query），大小写敏感；
- 命中 SHALL 同时跳过 OAuth2/OIDC 的浏览器 session 流与凭证校验（`ValidateAuth`）；免认证请求 SHALL NOT 执行 OAuth2 Connect JWT headers 注入；
- 认证之外的阶段 SHALL 保持原样执行且顺序不变：运行期封禁（`waf_ban`）、限流、WAF、维护模式均在认证之前，SHALL NOT 被免认证路径豁免；
- 非规范请求路径（不以 `/` 开头，或包含 `\`、NUL、`//`、`.` / `..` 路径段、`%2e` / `%2f` / `%5c`）SHALL NOT 获得豁免（fail-closed）；
- 访问日志 SHALL 仅在「认证本应生效、因免认证路径而跳过」的请求上追加 `auth_skip=1`；
- 本功能 SHALL NOT 新增独立事件表、不写独立日志、不加响应头。

### Auth exclude paths validation

加载与 `ingress validate` SHALL 拒绝以下配置：

- `auth.enabled: false` 或 `auth.type` 为空时配置非空 `exclude_paths`（静默 no-op）；
- 空条目 / 空 `match`、未知 `match_type`、非法正则；
- 条目命中认证回调路径：默认 `/oauth2/callback`、`oauth2.redirect_url` 的 path、`oidc.redirect_url` 的 path（含尾 `/` 变体）；
- 命中所有路径的规则：`prefix` 为 `/`，或正则等价于全匹配（`^.*$`、`^/.*$` 等）；
- 重复条目（同 `match_type` + 同 `match`）。

### Admin console for auth exclude paths

管理后台 SHALL 提供免认证路径的配置与展示：

- 路由编辑器「认证授权」区块 SHALL 提供免认证路径列表：字符串或显式写法、`match_type` 选择、`auto` 推断提示、上移 / 下移 / 删除；
- 校验 SHALL 与服务端一致：回调冲突、全匹配、重复、认证未启用、非法正则；存在错误时保存 SHALL 被阻止并提示原因；
- 认证试算 SHALL 支持输入请求 path，展示「免认证」或「需要认证」以及命中的第几条规则；
- 路由列表认证列 SHALL 展示免认证条数；路由详情 SHALL 展示免认证路径列表与匹配方式；
- 保存 SHALL 只写入 `auth.exclude_paths`（及其他既有受管 auth 键），SHALL NOT 覆盖 YAML 中其他 auth 配置；空列表 SHALL 清理该键。

## MODIFIED Requirements

### Service authentication

在既有 `backend.service.auth` 基础上扩展：认证执行前 SHALL 先对 `exclude_paths` 求值；命中时跳过认证，未命中时行为与之前完全一致（含 OAuth2 302、OIDC session、401 challenge、error_pages）。
