# design: 0008-static-resource-compression

## 落点与执行时序

### service 反向代理（`core/build.go` OnResponse）

上游响应头此时已 final（`go-zoox/proxy` 在 `modifyResponse` 之后才复制响应头并写状态行），顺序固定为：

1. service 响应头 / security / plugins / `X-Powered-By`（沿用原有顺序，不改）；
2. **header 侧决策**：状态码 200、无上游 `Content-Encoding`、无 `no-transform`、非 Range、静态后缀、
   路径不排除、`Content-Type` 可压缩、已知 `Content-Length` 在区间内；
3. **缓存存储（identity）**：`backend.cache` 在压缩前完成 store，缓存里永远是未压缩 body 与原始头；
4. **压缩**：改 header、包 `res.Body` 为按需编码 reader；已知上游长度 ≤ 1MiB 时缓冲回填精确
   `Content-Length`，更大 / 未知则 `ContentLength=-1` 走 chunked 流式；`compress=` 记录到访问日志；
5. 上游 `upstream_response_length` 在压缩前捕获，避免把压缩后长度记成上游长度。

`101 / Upgrade` 直接跳过（`go-zoox/proxy` 在 OnResponse 之后才 hijack，若改体会破坏升级流）。

### `file_server` handler

`file_server` 用 `os.ReadFile` + `mime.TypeByExtension` 整文件返回、天然支持 Range，因此：

- 压缩前先判 `Range` / `If-Range`，有则跳过（与「不做部分压缩」一致）；
- 后缀判定用**实际返回文件的扩展名**（请求 `/` 返回 `index.html` 时按 `.html`），请求侧静态后缀只作为
  `enabled` 之后的第二道闸；
- 压缩后回填精确 `Content-Length`。

### `backend.cache` 命中路径

缓存条目恒为 identity，命中时按客户端协商现场压缩（`compressionCodingForHandlerCache`）。同一条目可被
不同 `Accept-Encoding` 的客户端复用，不需要按编码拆 key；响应同样带 `Vary: Accept-Encoding`。若缓存条目
本身是上游压缩体（`passthrough` 下上游忽略 identity 且无 `Vary` 时不建议入缓存），只有客户端接受该编码才
直接返回。

### 不接管动态 handler

templates / `script` / `static_response` 不压缩：这些响应通常很小且动态，压缩收益低、与已有内容协商
（`Accept` 而非 `Accept-Encoding`）容易互相干扰；v1 明确不做，文档写明。

## 配置合并与编译

- 三层 merge：`global → rules[].compression → rules[].paths[].compression`，与 `security` 同语义；
  每层只覆盖显式设置字段。`enabled` 默认 **false**（块缺失 = 关闭），局部 `enabled: false` 可关闭该作用域。
- `levels` 逐编码继承（指针三态），`exclude_paths` 追加到继承列表，`algorithms` / `static_extensions` /
  `mime_types` 整体替换；`algorithms` 是**服务端偏好序**，只在 q 相同时做 tie-break，不压过客户端 q 值。
- `static_extensions` 省略 = 默认列表；显式 `[]` = 不按后缀限制（仅靠 Content-Type/其它 gate）。字段用
  `*[]string` 而不是 `[]string`：`go-zoox/tag` 会把空 YAML 列表解码成 nil，普通切片无法区分「省略」与
  「显式空」；指针三态（nil=省略 / 非 nil 空=关闭 / 非 nil 非空=白名单）才能让 YAML 表达完整语义。
- `exclude_paths` 兼容标量与 `{match, match_type}`；`match_type: auto` 的推断与 `auth.exclude_paths` 一致
  （regex 元字符 → regexp，末尾 `/` 或 `*` → prefix，否则 exact）。
- **`go-zoox/tag` v1.3.5 的限制**：`setValueMap` 不支持 `map[string]int`（会 panic
  `reflect: NumField of non-struct type int`），因此 `levels` 用固定 struct
  `CompressionLevels{Br,Zstd,Gzip,Deflate *int}`，而不是 map；YAML 形状保持 `levels: {br: 4, …}` 不变。
- 编译期（`compression.Compile`）校验：未知算法、级别越界（br 0–11 / gzip、deflate 1–9 / zstd 1–22 映射
  4 档）、`min_size`/`max_size` 负数、`min_size > max_size`、空 `exclude_paths` 条目、非法 regexp、未知
  `match_type`、后缀不以 `.` 开头、重复条目。

## 协商算法

解析 `Accept-Encoding` 为 `coding → q`（大小写不敏感、容忍多余空格/畸形项、缺省 q=1）：

1. 只保留服务端**启用且可用**的编码（`algorithms` 顺序即同 q tie-break 顺序）；
2. 客户端显式列出的编码按 q 降序，q 相同按服务端顺序；
3. `*` 只兜底未显式列出的编码；显式 `q=0` = 不接受；
4. 无可用编码 → identity（v1 不返回 406，避免把「旧客户端」直接打挂）。

浏览器对 br/zstd/gzip/deflate 的 q 值通常会区分（如 Chrome 对 br/zstd 给 1.0），因此实际效果是「浏览器
支持什么就用服务端偏好里的最优编码」。

## 编码器与性能

- 依赖：`andybalholm/brotli`、`klauspost/compress`（gzip/zstd）；deflate 用 zlib 格式（RFC 1950），
  gzip 用 RFC 1952，二者不同，注意 `Content-Encoding` 语义。
- 默认级别：br 4（纯 Go 编码器 > 5 明显变慢，静态资源 4 已接近 br 6 的体积收益）、zstd 3、
  gzip/deflate 5；全部可通过 `levels` 覆盖。
- 编码器 `sync.Pool` 按算法复用，`Reset`/`Close` 必须成对；`brotli.Writer` 不支持并发复用。
- `max_size` 只对已知 `Content-Length` 生效（流式响应无法预知大小）；缺省 0 = 不限，由运维按 CPU 预算
  自行设置。
- 不缓存「压缩后变体」：v1 现场压、缓存只存 identity，避免为每个 `Accept-Encoding` 组合膨胀缓存。

## 上游与缓存的取舍

- 默认 `passthrough`：不改写客户端 `Accept-Encoding`，上游已压缩（gzip）则原样透传、不二次压缩，
  `compress=upstream`；代价是 br/zstd 基本不会由 ingress 产出（除非上游返回 identity）。
- `prefer_identity`：对命中静态策略的请求向上游发 `Accept-Encoding: identity`，由 ingress 统一协商压缩，
  才能稳定拿到 br/zstd。注意这只影响**命中策略**的静态请求，不影响动态/其它路径。
- 缓存风险提示：`passthrough` + 上游压缩且**不返回 `Vary: Accept-Encoding`** 时，缓存可能存进压缩体并
  发给不接受该编码的客户端；文档建议 `prefer_identity` 或缓存 `skip_vary`。

## 已知边界 / 风险

- 不做转码：客户端不接受上游编码时透传（v2 再考虑解码重编码）。
- 不压 HEAD、Range/206、304/204、SSE、`no-transform`、已压缩 MIME、`octet-stream`。
- `file_server` 自身支持 Range；压缩开启后 Range 请求走未压缩分支，保证 `206` 语义正确。
- 压缩是 CPU 放大器：静态资源 + `max_size` + 级别上限是默认防线；高并发场景建议前面再套一层支持
  `Vary` 的 CDN。
- 上游已经有 `Content-Encoding`（包括 `gzip, br` 多值）时一律视为不透明、跳过。

## 验证

- 单测：`core/compression/compression_test.go`（编译/合并/协商/编码器/MIME/排除路径）。
- 集成：`core/compression_build_test.go`（service / file_server / cache hit / Range / index.html /
  上游已压缩透传）、`core/compression_validate_test.go`（非法配置拒绝）。
- 配置加载：`core/load_config_file_test.go` 的 `TestLoadConfigFile_DecodesCompressionLevels`（tag 回归）。
- 手工 smoke：`examples/compression/*.yaml` + `ingress validate`；本地 18080/18081 实测四编码协商、
  `Vary`、`Content-Length`、`compress=` 日志字段（见 tasks.md 验证记录）。
