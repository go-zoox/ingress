# 静态资源压缩

Ingress 可以对静态响应做实时压缩，并按客户端支持的编码自动选择 **Brotli（`br`）**、**Zstandard（`zstd`）**、
**gzip** 或 **deflate**。该功能**默认关闭**，只面向**静态资源流量**——service 反向代理的上游与
`file_server` handler 后端，不处理动态 handler。

它是**响应侧**功能：请求照常走路由、认证、WAF 与缓存；由压缩器在链路末端判断该响应是否允许压缩、用哪种编码。

## 配置

```yaml
compression:
  enabled: true
  algorithms: [br, zstd, gzip, deflate]
  levels: { br: 4, zstd: 3, gzip: 5, deflate: 5 }
  min_size: 1024
  max_size: 0
  static_extensions: ['.html', '.htm', '.css', '.js', '.mjs', '.json', '.map', '.svg', '.txt', '.xml', '.wasm', '.webmanifest']
  mime_types: []
  exclude_paths: []
  upstream_accept_encoding: passthrough
```

配置块可以写在全局、规则和路径后端三处：

- 全局 `compression:`——所有路由的基线；
- `rules[].compression`——该 host 的覆盖；
- `rules[].paths[].compression`——该路径后端的覆盖。

合并顺序为 **全局 → 规则 → 路径**：每一层只覆盖自己显式设置的字段，因此像
`compression: { min_size: 0 }` 这样两行的局部块，其余字段仍继承上层。局部写 `enabled: false`
即可关闭该作用域的压缩，不需要重复整块配置。列表字段的合并规则各不相同：`levels` 按编码逐项合并，
`exclude_paths` 的条目会**追加**到继承列表（下层的排除项始终生效），而 `algorithms`、
`static_extensions`、`mime_types` 一旦设置就替换继承列表。

## 字段

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `enabled` | bool | `false` | 总开关。配置块缺失即功能关闭；多层配置时，最具体层的显式取值生效。 |
| `algorithms` | list | `[br, zstd, gzip, deflate]` | 服务端允许产出的编码，**按服务端偏好顺序**排列。仅作为同 q 值的 tie-break，客户端 `q`（quality）值始终优先。 |
| `levels` | map | `{br: 4, zstd: 3, gzip: 5, deflate: 5}` | 各算法的压缩级别：`br` 0–11，`gzip`/`deflate` 1–9，`zstd` 1–22（内部映射为 4 档）。局部 `levels` 按编码逐项与继承值合并。 |
| `min_size` | int | `1024` | 已知上游 `Content-Length` 小于该值时不压缩；`0` 表示不设下限。 |
| `max_size` | int | `0` | 已知 `Content-Length` 大于该值时不压缩；`0` 表示不限，非 0 时必须 ≥ `min_size`。 |
| `static_extensions` | list | `.html .htm .css .js .mjs .json .map .svg .txt .xml .wasm .webmanifest` | 静态资源后缀白名单。service 反代按**请求 path** 后缀判断；`file_server` 改按**实际返回文件**的后缀判断（因此 `/` 返回 `index.html` 也可以压缩）。省略字段即使用默认值；显式 `[]` 表示**不按后缀限制**（MIME 等响应侧判定仍然生效）。 |
| `mime_types` | list | `[]` | 在内置可压缩列表之外**追加**允许压缩的 `Content-Type`。内置黑名单与已压缩类型（图片、`woff2` 等字体、zip、pdf、`application/octet-stream` 等）永远跳过。 |
| `exclude_paths` | list | `[]` | 有序的路径排除列表，首个匹配生效。条目可以是标量或 `{match, match_type}`；`match_type` 为 `auto` / `exact` / `prefix` / `regexp`，`auto` 的推断规则与 `auth.exclude_paths` 相同（含正则元字符 → regexp，结尾 `/` 或 `*` → prefix，否则 exact）。标量条目在配置文件加载时会被归一化为 `{match: …}`；局部条目会追加到继承列表。 |
| `upstream_accept_encoding` | string | `passthrough` | **发给上游的请求**如何处理编码：`passthrough` 原样转发客户端 `Accept-Encoding`；`prefer_identity` 对命中静态资源策略的请求发 `identity`。 |

## 请求与响应判定

只有以下**请求**条件全部满足时才会尝试压缩：

- 方法为 **`GET`**——`HEAD` 永不压缩；
- 不是 `Range` 请求（`file_server` 同样适用）；
- 静态资源后缀命中 `static_extensions`（列表被显式置空时除外）：service 反代看请求 path，`file_server` 看实际返回的文件；
- 请求 path **不**命中 `exclude_paths`。

并且以下**响应**条件全部满足：

- 状态码为 **`200`**；
- 上游没有携带 `Content-Encoding`（空值或 `identity` 视为未压缩）；
- `Content-Type` 可压缩——内置允许列表（除 `text/event-stream` 外的大部分 `text/*`、JavaScript、JSON、XML、SVG、`application/wasm` 等）加上 `mime_types`，再排除内置黑名单与已压缩类型；
- 没有 `Cache-Control: no-transform`；
- 不是 `Range` 请求，也不是 `206` / `304` / `204` / `101` / SSE；
- 已知 `Content-Length` 落在 `[min_size, max_size]` 区间内。大小限制只在**已知**长度时生效；chunked 响应由其余判定把关。

## 协商与优先级

响应编码由请求的 `Accept-Encoding` 与配置的 `algorithms` 协商得出。客户端 `q` 值先决定胜负；
`algorithms` 的顺序只在同 `q` 值之间做 tie-break。例如在默认顺序 `[br, zstd, gzip]` 下，客户端发送
`Accept-Encoding: gzip;q=1.0, br;q=0.8` 时得到 **gzip**，因为客户端更偏好它。

未在 `algorithms` 中启用的编码会被忽略。客户端没有可用编码时返回 **identity**——v1 不会返回
`406 Not Acceptable`。

## 上游已压缩（passthrough 与 `prefer_identity`）

如果上游响应已经带有 `Content-Encoding`，ingress 会**原样透传、绝不二次压缩**——预压缩文件、以及
自身就会压缩的上游，都由同一规则保护。

默认的 `upstream_accept_encoding: passthrough` 把客户端 `Accept-Encoding` 原样发给上游，上游因此能看到
客户端支持的全部编码。当上游本身就用 gzip 压缩时，两端都省 CPU；**但** `br` / `zstd` 只有在上游返回
identity 响应体时才有机会生效。若希望始终由 ingress 选择最优编码，可用 `prefer_identity`：对命中静态资源
策略的请求向上游发送 `Accept-Encoding: identity`，拿回 identity 字节后由自己压缩。

| | `passthrough`（默认） | `prefer_identity` |
| --- | --- | --- |
| 上游请求 | 客户端 `Accept-Encoding` 不变 | 命中的静态请求发 `identity` |
| 上游已压缩 | 压缩体原样透传，不重压 | 上游被要求返回 identity，ingress 负责压缩 |
| ingress 产出 `br` / `zstd` | 仅当上游返回 identity 时 | 始终可用 |
| 额外 CPU | 更低（压缩体直接透传） | 更高（每次命中由 ingress 压缩） |
| 磁盘上的预压缩文件 | 原样返回 | 仍原样返回（已带编码） |

v1 **不做转码**：上游选择的编码即使客户端没有声明支持，也仍然透传（先解码再重编码不在 v1 范围内）。

## 压缩响应的头部处理

响应由 ingress 压缩时：

- 设置 `Content-Encoding` 为实际选中的编码；
- `Content-Length` 在能算出来时回填为压缩后长度：`file_server` 与响应缓存命中总能算出；service 反代在已知上游长度且不超过 **1 MiB** 时会先缓冲再回填；更大或长度未知的响应体则删除 `Content-Length`，以 **chunked** 方式流式输出；
- 追加 `Vary: Accept-Encoding`（没有则新建），让下游缓存区分不同编码；
- 强 `ETag` 弱化为 `W/…`（字节表示已改变）；
- 删除 `Content-MD5`（载荷哈希已失效）。

`gzip` 是 RFC 1952 格式；`deflate` 是 **zlib** 格式（RFC 1950），不是裸 deflate。

## 与 HTTP 响应缓存（`backend.cache`）的交互

响应缓存永远存 **identity** 响应体，出缓存时现场压缩：

- 缓存命中按每个客户端的协商结果现场压缩，共享同一份 identity 条目；
- 若缓存条目本身就是上游压缩体，只有客户端接受该编码时才会使用，否则回源。

风险组合是默认的 `passthrough` 加上「上游会压缩、但不发 `Vary: Accept-Encoding`」：缓存条目与下游缓存
无法分辨存储的响应体是哪种编码。该场景建议改用 `prefer_identity`——或者在缓存侧设置 `backend.cache`
的 `skip_vary`，避免 Vary 导致的跳过。缓存字段本身见[响应缓存指南](/zh/guide/caching)。

## 访问日志

请求命中压缩策略（路由启用、方法为 `GET`、通过请求侧静态判定）时，访问日志行会携带 `compress=` 字段；
从未进入策略的请求（非静态 path、非 `GET`）不输出该字段：

```text
203.0.113.44 app.example.com -> app.internal:8080 "GET /assets/app.css HTTP/1.1" 200 8ms cache_hit=0 waf_block=0 ban_block=0 rate_limit_block=0 maintenance_block=0 real_ip=203.0.113.44 referer=- ua=curl/8.0 xff=- tls_protocol=- tls_cipher=- upstream_status=200 upstream_response_length=1024 upstream_response_time=8ms compress=br
```

| 取值 | 含义 |
| --- | --- |
| `br` / `zstd` / `gzip` / `deflate` | ingress 用该编码压缩了响应 |
| `upstream` | 上游响应已压缩，原样透传 |
| `off` | 请求命中压缩策略，但响应未压缩（被响应侧判定跳过） |

## 限制

- v1 **不做转码**：不接受上游编码的客户端仍会收到该编码；
- **不做 `HEAD` 压缩**：HEAD 响应原样返回；
- **不压动态 handler**：templates / `script` 等 handler 不参与，只做 service 反代与 `file_server`；
- **不返回 `406`**：无法协商时回退到 identity；
- **不做部分压缩**：`Range` 请求与 `206` 响应会被跳过。

## 排障

1. **完全没有 `Content-Encoding`。** 依次检查：`compression.enabled: true` 是否覆盖到匹配的路由；方法是否为 `GET`；path 后缀是否允许且未被排除；上游是否已经带了 `Content-Encoding`；状态码是否为 `200`；`Content-Type` 是否可压缩（用 `curl -s -D - -o /dev/null -H 'Accept-Encoding: gzip' <url>` 看类型——`curl -sI` 发的是 `HEAD`，永不压缩，看不到 `Content-Encoding`）；响应体是否小于 `min_size`；是否带了 `Cache-Control: no-transform`；是否为 `Range` 请求。
2. **客户端支持 `br` 却返回 `gzip`。** 上游先压缩了，默认 `passthrough` 直接透传；想让 ingress 选择编码就改用 `prefer_identity`。
3. **响应被压了两次或出现乱码。** 检查上游/代理链路：已带 `Content-Encoding` 的响应不能再被第二层压缩；ingress 自身不会二次压缩。
4. **共享缓存返回了错误编码。** 若 `passthrough` 与上游压缩体、且无 `Vary` 同时出现，改用 `prefer_identity`（缓存存 identity、按客户端压缩），或在 `backend.cache` 上设置 `skip_vary`；参见上文缓存交互一节。
5. **日志里 `compress=off`。** 说明请求命中了策略但被响应侧判定拒绝——状态码、内容类型与大小限制是常见原因。

## 可运行示例

全局基线、规则/路径覆盖、以及 `prefer_identity` + 缓存的组合，见[压缩示例](/zh/examples/compression)。相关指南：
[HTTP 响应缓存](/zh/guide/caching)、[安全响应头](/zh/guide/security-headers)。
