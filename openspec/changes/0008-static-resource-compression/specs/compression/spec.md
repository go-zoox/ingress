# compression 规格增量（0008）

## ADDED

### Requirement: 静态资源响应按客户端协商压缩

当 `compression` 在有效作用域内 `enabled: true`、请求为 `GET`、请求 path 命中 `static_extensions` 且不命中
`exclude_paths` 时，ingress 必须对状态 `200`、无上游 `Content-Encoding`（空 / `identity` 视为未压缩）、
`Content-Type` 可压缩、无 `Cache-Control: no-transform`、非 `Range`/`206`/`304`/`204`/`101`/SSE 的响应，
按 `Accept-Encoding` 协商 `br` / `zstd` / `gzip` / `deflate` 中一个编码进行压缩。

#### Scenario: 浏览器支持 br

- GIVEN `compression.enabled: true`，站点返回未压缩的 `/app.css`（`Content-Type: text/css`）
- WHEN 请求带 `Accept-Encoding: br, gzip`
- THEN 响应 `Content-Encoding: br`
- AND 响应带 `Vary: Accept-Encoding`
- AND 压缩后 body 可解压还原为原始内容

#### Scenario: 客户端 q 值优先于服务端顺序

- GIVEN `algorithms: [br, zstd, gzip, deflate]`
- WHEN 请求带 `Accept-Encoding: gzip;q=1.0, br;q=0.8`
- THEN 响应 `Content-Encoding: gzip`
- AND 同 q 时按 `algorithms` 顺序取第一个

#### Scenario: 无可用编码回退 identity

- WHEN 请求带 `Accept-Encoding: identity`（或四种编码都 `q=0`）
- THEN 响应不带 `Content-Encoding`（不返回 406）

### Requirement: 上游已压缩的响应绝不二次压缩

响应已带非空、非 `identity` 的 `Content-Encoding`（含 pre-compressed 文件与多值编码）时，ingress 必须原样
透传响应体与头，不得再设置 `Content-Encoding`。

#### Scenario: passthrough 下上游 gzip

- GIVEN `upstream_accept_encoding: passthrough`（默认）
- WHEN 上游返回 `Content-Encoding: gzip` 的静态资源
- THEN 客户端收到同一 gzip 响应体
- AND 访问日志出现 `compress=upstream`

#### Scenario: prefer_identity 时由 ingress 产出 br

- GIVEN `upstream_accept_encoding: prefer_identity` 且请求命中静态策略
- WHEN ingress 向上游请求
- THEN 上游收到 `Accept-Encoding: identity`
- AND 若客户端支持 br，响应 `Content-Encoding: br`

### Requirement: 三层配置合并与局部关闭

`compression` 可配置在全局、`rules[].compression`、`rules[].paths[].compression`；合并顺序
global → rule → path，每层只覆盖显式设置的字段，`levels` 逐编码继承、`exclude_paths` 追加、
`algorithms` / `static_extensions` / `mime_types` 整体替换；局部 `enabled: false` 必须关闭该作用域。

#### Scenario: path 覆盖 min_size 不影响其它 host

- GIVEN 全局 `min_size: 1024`，某 rule 的 path 设置 `min_size: 0`
- WHEN 同一静态资源分别经该 path 与其它 host 访问
- THEN 该 path 下小文件被压缩，其它 host 下小文件不压缩

#### Scenario: rule 级关闭

- GIVEN 全局 `enabled: true`，某 rule 设置 `enabled: false`
- THEN 该 rule 命中的静态资源不压缩，其它 host 不受影响

### Requirement: 压缩后响应头正确

压缩响应必须设置 `Content-Encoding`；`Content-Length` 删除或重算为压缩后精确值（`file_server`、缓存命中、
service 已知上游长度且 ≤ 1MiB 时必须精确，否则走 chunked）；追加 `Vary: Accept-Encoding`；强 `ETag` 弱化为
`W/`；删除 `Content-MD5`。gzip 为 RFC 1952、deflate 为 zlib（RFC 1950）。

#### Scenario: 强 ETag 弱化

- GIVEN 上游返回 `ETag: "abc"` 且响应被压缩
- THEN 响应头为 `ETag: W/"abc"`
- AND 不再带 `Content-MD5`
- AND `Vary: Accept-Encoding` 存在

### Requirement: 与响应缓存正确协作

`backend.cache` 必须存放 identity body；缓存命中时按客户端协商现场压缩，同一缓存条目可服务不同
`Accept-Encoding` 的客户端；缓存条目本身为上游压缩体时，只有客户端接受该编码才直接返回。

#### Scenario: 缓存命中压缩

- GIVEN 静态资源首次请求被缓存（identity）
- WHEN 第二次请求带 `Accept-Encoding: br`
- THEN 缓存命中（无回源）并返回 `Content-Encoding: br`
- AND 访问日志同时出现 `cache_hit=1` 与 `compress=br`

### Requirement: 配置校验与可观测

`ingress validate` 必须拒绝未知算法、级别越界、`min_size`/`max_size` 负数、`min_size > max_size`、
`exclude_paths` 非法/空/全匹配 regexp、未知 `match_type`、`static_extensions` 不以 `.` 开头等配置。
访问日志在命中策略时新增 `compress=` 字段，取值 `br|zstd|gzip|deflate|upstream|off`。

#### Scenario: 非法配置被拒绝

- WHEN 配置 `algorithms: [gzip]` 但 `gzip` 缺 `type`，或 `type: deflate` 用 `gzip` 级别
- THEN `ingress validate` 报错，进程不启动

#### Scenario: 日志可区分未压缩原因

- GIVEN 请求命中静态策略但响应为 `no-transform` 或已压缩类型
- THEN 访问日志 `compress=off`（或 `compress=upstream`）
