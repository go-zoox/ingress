# change: 0008-static-resource-compression（静态资源多编码压缩）

## 为什么

Ingress 目前只做转发，静态资源的压缩完全依赖上游（Nginx / 静态站点容器）是否开启。这带来三个问题：

1. **编码能力被上游下限锁死**：多数上游只开 gzip，客户端明明支持 `br` / `zstd` 也只能拿到 gzip；想让
   上游产出 br/zstd，就得在每个上游单独装模块、单独配置，无法在网关层统一。
2. **无法按网关策略统一治理**：压缩开关、压缩质量、最小/最大体积、按 path 排除（如登录页、已压缩的下载
   文件）等策略，散落在各个上游配置里；接入新服务时容易被遗漏。
3. **与响应缓存 / 日志没有联动**：`backend.cache` 存的是上游返回的编码，无法按客户端协商复用；
   访问日志也无法回答「这条响应到底压没压、用的什么算法」。

因此需要在 ingress 侧增加**静态资源多编码压缩**：在网关统一开启、按 host/path 覆盖，对未压缩的静态响应
按客户端协商结果现场压缩，同时明确「上游已压缩绝不二次压缩」的边界，避免破坏现有链路。

## 做什么

- **配置（三层合并，与 `security` 相同语义）**：新增 `compression` 块，可写在全局、
  `rules[].compression`、`rules[].paths[].compression`；默认 `enabled: false`（配置块缺失 = 功能关闭），
  合并顺序 global → rule → path，每层只覆盖显式设置的字段，局部 `enabled: false` 可关闭该作用域。
- **字段**：`enabled`、`algorithms`（默认 `[br, zstd, gzip, deflate]`，服务端偏好顺序，仅做同 q 值的
  tie-break）、`levels`（默认 `{br: 4, zstd: 3, gzip: 5, deflate: 5}`；范围 br 0–11、gzip/deflate 1–9、
  zstd 1–22 映射 4 档）、`min_size`（默认 1024，已知 `Content-Length` 小于该值不压，0 = 不设下限）、
  `max_size`（默认 0 = 不限）、`static_extensions`（默认 `.html .htm .css .js .mjs .json .map .svg .txt
  .xml .wasm .webmanifest`；省略 = 默认，显式 `[]` = 不按后缀限制）、`mime_types`（默认 `[]`，内置可压缩
  列表之外追加允许的 `Content-Type`；内置黑名单/已压缩类型永远跳过）、`exclude_paths`（有序、首匹配生效，
  标量或 `{match, match_type}`，`match_type: auto/exact/prefix/regexp`，`auto` 推断同
  `auth.exclude_paths`）、`upstream_accept_encoding`（`passthrough` 默认 / `prefer_identity`）。
- **请求侧判定**：仅 `GET`（HEAD 跳过）；请求 path 后缀命中 `static_extensions`；path 不命中
  `exclude_paths`。
- **响应侧判定**：状态 `200`、上游无 `Content-Encoding`（空/`identity` 视为未压缩）、`Content-Type` 可压缩
  （内置 `text/*` 除 `text/event-stream`，JS/JSON/XML/SVG/wasm 等；图片、`woff2` 等字体、zip、pdf、
  `octet-stream` 跳过）、无 `Cache-Control: no-transform`、非 `Range`/`206`/`304`/`204`/`101`/SSE、已知
  `Content-Length` 在 `[min_size, max_size]` 内。
- **协商**：按 `Accept-Encoding` 协商 br/zstd/gzip/deflate；客户端 q 值优先，服务端 `algorithms` 顺序只做
  同 q 的 tie-break；无可用编码 → identity（v1 不返回 406）。
- **上游已压缩**：原样透传、绝不二次压缩；`passthrough` 默认不改写发给上游的 `Accept-Encoding`（上游 gzip
  时省 CPU），`prefer_identity` 对命中策略的静态请求发 `identity`，由 ingress 统一压缩，使 br/zstd 生效。
- **压缩响应头**：设置 `Content-Encoding`；删除/重算 `Content-Length`（流式 chunked，`file_server`/缓存命中
  回填精确值）；追加 `Vary: Accept-Encoding`；强 `ETag` 弱化为 `W/`；删除 `Content-MD5`；gzip 为 RFC 1952、
  deflate 为 zlib（RFC 1950）。
- **与 `backend.cache` 的交互**：缓存永远存 identity body，命中时按客户端协商现场压缩；缓存条目本身是上游
  压缩体时，只有客户端接受该编码才用，否则回源。默认 `passthrough` + 上游压缩且无 `Vary` 的组合有缓存
  风险，文档提示改用 `prefer_identity` 或缓存侧 `skip_vary`。
- **可观测**：access log 新增 `compress=` 字段，取值 `br|zstd|gzip|deflate|upstream|off`
  （`upstream` = 上游已压缩透传，`off` = 未压缩）。
- **配置加载归一化**：`exclude_paths` 的标量条目在 `LoadConfigFile` 中归一化为 `{match: …}`（与
  `auth.exclude_paths` 同款 `go-zoox/tag` 规避），覆盖 global / rule / path 三层。
- **落点**：只做 service 反向代理与 `file_server` 两条响应链路（含 `backend.cache` 命中路径），不接管动态
  handler。
- **交付**：EN/ZH 指南、examples（`examples/compression/` + docs 中英示例页）、AGENTS.md 记录、
  admin 控制台配置模块与路由覆盖（本变更内实现）。

## 不做什么

- **不做转码**：客户端不接受上游编码时，v1 仍原样透传（先解码再重编码留待 P2）。
- **不压 HEAD**：HEAD 响应不压缩。
- **不压动态 handler**：templates / `script` 等 handler 不参与。
- **不返回 406**：协商失败回退 identity。
- **不做部分压缩**：`Range` 请求与 `206` 响应直接跳过。
- **不改上游行为**：`passthrough` 模式下不剥离/不改写客户端 `Accept-Encoding`；`prefer_identity` 只影响
  命中静态策略的请求。
- **不引入新的缓存键语义**：缓存仍按原有 key 存 identity，不把 `Accept-Encoding` 加进缓存键。

## 影响面

| 区域 | 内容 |
| --- | --- |
| `core/config.go` / `core/rule/rule.go` | 新增全局 `Compression` 与 `rules[].compression` / `paths[].compression` 字段 |
| `core/rule/compression.go` | 配置结构与 YAML 标签（`Compression`、`CompressionLevels`、`CompressionExcludePath`） |
| `core/load_config_file.go` | `exclude_paths` 标量归一化（global / rule / path） |
| `core/compression/`（新增） | 编译（三层 merge、算法/级别校验）、`Accept-Encoding` 协商、MIME/后缀/路径判定、编码写入 |
| `core/build.go` | service 反代、`file_server`、`backend.cache` 三个落点接入；响应头处理 |
| `core/accesslog.go` | 新增 `compress=` 字段 |
| `core/validate.go` + `core/prepare.go` | `ingress validate` 校验（区间、未知算法、非法 regexp 等）、prepare 编译 |
| `core/admin/`（web + go） | 全局 `compression` 配置模块、路由/路径覆盖表单 |
| `examples/compression/` | `basic.yaml` / `overrides.yaml` / `prefer-identity.yaml` |
| `docs/guide/compression.md`、`docs/zh/guide/compression.md` | 配置字段、协商、上游取舍、缓存交互、日志、限制、排障 |
| `docs/examples/compression.md`、`docs/zh/examples/compression.md` | 嵌入示例与验证命令 |
| `docs/.vitepress/config.ts` | EN/ZH guide 与 examples 侧边栏登记 |
| `AGENTS.md` | 新增 `## Static asset compression` 一节 |
| `openspec/changes/0008-static-resource-compression/` | 本提案 |

## 验收

- [x] `compression.enabled: true` 时，`Accept-Encoding: br, gzip` 的静态 GET 返回 `Content-Encoding: br`，
      且带 `Vary: Accept-Encoding`，无 `Content-MD5`，强 `ETag` 弱化为 `W/`；`Content-Length` 为压缩后
      精确值（`file_server` / 缓存命中 / 已知上游长度且 ≤ 1MiB），否则省略走 chunked。
- [ ] 客户端 q 值优先于服务端顺序：`gzip;q=1.0, br;q=0.8` 返回 gzip；同 q 时按 `algorithms` 顺序。
- [ ] 只开 gzip 的客户端拿到 gzip；无可用编码的客户端拿到 identity（不返回 406）。
- [ ] 上游已带 `Content-Encoding` 的响应原样透传（不二次压缩），`compress=upstream`。
- [ ] `min_size` / `max_size` 只对已知 `Content-Length` 生效；`HEAD`、`Range`/`206`、`304`、SSE、
      `Cache-Control: no-transform`、已压缩 MIME 均不压缩。
- [ ] 三层合并：rule/path 局部 `enabled: false` 关闭；path 覆盖 `min_size`/`algorithms` 生效且不影响其它 host。
- [ ] `exclude_paths` 标量在配置文件加载时归一化为 `{match: …}`，`auto` 推断与 `auth.exclude_paths` 一致。
- [ ] `prefer_identity` 时上游收到 `identity`；`passthrough` 时上游收到客户端原始 `Accept-Encoding`。
- [ ] `backend.cache` 命中时按客户端协商现场压缩，缓存内为 identity body。
- [ ] access log 出现 `compress=`，取值限于 `br|zstd|gzip|deflate|upstream|off`。
- [ ] `ingress validate` 拒绝非法配置（未知算法、越界 level、非法 `exclude_paths` regexp 等）。
- [ ] 文档、示例可运行（`ingress validate -c examples/compression/*.yaml` 通过），EN/ZH 侧边栏与示例页可访问。
