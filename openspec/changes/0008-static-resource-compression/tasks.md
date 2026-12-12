# tasks: 0008-static-resource-compression

> 状态：实现与自测完成（Go 后端 + 管理后台 UI + 文档/示例/openspec）。`[x]` 已完成。

## 1. 规格

- [x] `proposal.md`：为什么/做什么/不做什么/影响面/验收
- [x] `design.md`：落点时序、三层合并、tag 限制（`levels` 改 struct）、协商算法、上游与缓存取舍、风险
- [x] `specs/compression/spec.md`：Requirement 增量

## 2. 后端

- [x] `core/rule/compression.go`：`Compression` / `CompressionLevels`（固定 struct）/ `CompressionExcludePath`（Scalar/Pattern，match_type 推断）
- [x] `core/rule/rule.go`：`rules[].compression`、`rules[].paths[].compression`
- [x] `core/config.go`：全局 `compression`
- [x] `core/compression/`：Compile（三层 merge + 校验）、`Accept-Encoding` 协商、MIME/后缀/exclude_paths 判定、编码器写出（`Writer`/`Compress`/`Pool`）
- [x] `core/build_compression.go`：三个落点 helper（service OnResponse / file_server / cache hit）、`CompressResponseWriter`、`SetCompressedResponseHeaders`、`compressionBufferResponse`（≤1MiB 回填 CL）、Range 前置判断
- [x] `core/build.go`：service OnResponse、file_server、cache hit 接入；`upstream_response_length` 在压缩前捕获；`compress=` 写日志
- [x] `core/accesslog.go`：`accessLogMeta.Compress`
- [x] `core/validate.go` / `core/prepare.go` / `core/core.go`：`ingress validate` 校验 + prepare 编译 + `CompressionProfileFor`
- [x] `core/load_config_file.go`：global / rule / path 三层 `exclude_paths` 标量归一化（`go-zoox/tag` 规避）
- [x] `core/admin/service/config_module.go`：`configModuleDefs` 新增 `compression` 模块（否则 `/config/modules(/merge)` 返回 `unknown module`）
- [x] `go.mod`/`go.sum`：新增 `andybalholm/brotli`、`klauspost/compress`（版本见 go.mod）

## 3. 测试

- [x] `core/compression/compression_test.go`：默认值/合并/非法配置/协商表/编码器 round-trip/MIME/后缀/exclude_paths/regexp 缓存文件
- [x] `core/compression_build_test.go`：service 四编码协商 + `Vary`/CL/ETag/`upstream` 透传；file_server 压缩 + index.html 按实际扩展名 + Range 跳过；cache 命中压缩
- [x] `core/compression_validate_test.go`：未知算法、type=deflate、`gzip` 缺 type、级别越界、min>max、路径正则非法/全匹配
- [x] `core/load_config_file_test.go`：`TestLoadConfigFile_DecodesCompressionLevels`（tag map→struct 回归）
- [x] `go test ./core/compression/ ./core/` 通过（`core/admin/service` 的 `TestParseAdminConsoleAccessLog` 等为环境相关既有失败，与本变更无关）
- [x] `go vet ./core/compression/ ./core/` 通过
- [x] `ingress validate -c examples/compression/{basic,overrides,prefer-identity}.yaml` 全部 valid

## 4. 文档 / 示例

- [x] `docs/guide/compression.md` + `docs/zh/guide/compression.md`（字段、协商、上游取舍、缓存、日志、限制、排障）
- [x] `docs/examples/compression.md` + `docs/zh/examples/compression.md`（嵌入 `examples/compression/`）
- [x] `docs/.vitepress/config.ts` EN/ZH 侧边栏登记；`docs/index.md` 特性列表
- [x] `docs/guide/configuration.md` + `docs/zh/guide/configuration.md`：`compress=` 访问日志字段说明
- [x] `examples/compression/`：`basic.yaml` / `overrides.yaml` / `prefer-identity.yaml`；`examples/README.md` 索引
- [x] `AGENTS.md`：`## Static asset compression` 一节
- [x] `openspec/changes/0008-static-resource-compression/`：proposal/design/tasks/specs

## 5. 管理后台可视化配置（admin-ui 并行）

- [x] `core/admin/web/src/lib/compressionConfig.ts`：`rules[].compression` / `paths[].compression` 读取/写入/校验（`enabled` 三态、空值省略、levels 指针语义、exclude_paths auto 推断）
- [x] `core/admin/web/src/components/config/CompressionFormFields.tsx`：全局 / 规则 / 路径共用表单字段
- [x] `core/admin/web/src/components/config/RuleEntityFormSections.tsx`：Host / Path 侧边栏「压缩」小节（含覆盖开关与徽标）
- [x] `core/admin/web/src/components/ConfigModuleForm.tsx`：全局 `compression` 模块表单（传 `onDocChange`，tsc 通过）
- [x] `core/admin/web/src/components/ConfigModulesPanel.tsx`：压缩模块 auto-apply 前校验闸门
- [x] `core/admin/web/src/lib/configEntities.ts`：映射 + `ruleSummary`/`pathSummary` 的 ` · 压缩 …` 展示 + 保存闸门
- [x] `core/admin/web/src/lib/compressionConfig.test.ts`：27 个 vitest 用例
- [x] 验证：`pnpm test` 24 files / 288 tests 全绿；`pnpm run build`（`tsc -b && vite build`）成功（`npm_config_manage_package_manager_versions=false`）
- [x] Go 侧 API 联调：`POST /api/v1/config/modules` 返回 `compression` 模块（label 压缩）；`POST /config/modules/merge` → `/config/validate` → `PUT /config` → `POST /reload` 后配置生效，`GET /app.css` 返回 `Content-Encoding: gzip` + `Vary` + 压缩后 `Content-Length`

## 6. 验证记录（手工 smoke，2026-12-12）

本地：`/tmp/compress-smoke/`（ingress 18080；`file.example.com` → file_server；`proxy.example.com` →
`python3 -m http.server 18081`），非提交内容。结果：

- 四编码协商：file_server 与 proxy 在 `Accept-Encoding: br|zstd|gzip|deflate` 下分别返回对应
  `Content-Encoding`；`gzip;q=1.0, br;q=0.8` 返回 gzip；`*` 返回 br；`q=0` 全拒绝 → identity；
- `Vary: Accept-Encoding` 存在；file_server / cache 命中 CL 精确；proxy 已知上游 CL ≤ 1MiB 时 CL 精确；
- `Range` 请求（file_server / proxy 206）不压缩；`/` 返回 `index.html` 按 `.html` 压缩；
- 访问日志 `compress=` 出现 `br|zstd|gzip|deflate|off`；`upstream_response_length` 为上游 identity
  长度（如 9620 而非压缩后 1102）。
