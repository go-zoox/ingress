# 静态资源压缩示例

源代码：[`examples/compression/`](https://github.com/go-zoox/ingress/tree/master/examples/compression)。

静态资源压缩**默认关闭**；以下文件覆盖三种常见用法：全局基线、规则/路径覆盖、以及
`prefer_identity` 与响应缓存的组合。

## 全局基线

只开启一次，全部路由沿用默认值：按客户端 `Accept-Encoding` 协商 `br` / `zstd` / `gzip` / `deflate`，
1024 字节下限，静态后缀白名单。

<<< @/../examples/compression/basic.yaml{yaml}

验证：

```bash
ingress validate -c examples/compression/basic.yaml
```

```bash
curl -sI -H "Host: app.example.com" \
  -H "Accept-Encoding: br, gzip" \
  http://127.0.0.1:8080/assets/app.css
# Content-Encoding: br
# Vary: Accept-Encoding
```

## 规则与路径覆盖

`rules[].compression` 可关闭整个 host 的压缩（示例中的管理控制台）；`rules[].paths[].compression`
只覆盖单个路径后端的个别字段——`min_size: 0` 让很小的资源也压缩、算法列表收窄，`enabled: false`
让已压缩的下载文件跳过。规则级 `exclude_paths` 使用标量简写，在配置加载时会被归一化为 `{match: …}`。

<<< @/../examples/compression/overrides.yaml{yaml}

验证：

```bash
ingress validate -c examples/compression/overrides.yaml
```

```bash
# 即使小于默认 min_size 1024 也压缩
curl -sI -H "Host: www.example.com" -H "Accept-Encoding: br" \
  http://127.0.0.1:8080/assets/tiny-icon.svg
# 被 exclude_paths 排除 -> 无 Content-Encoding
curl -sI -H "Host: www.example.com" -H "Accept-Encoding: br" \
  http://127.0.0.1:8080/assets/vendor/lib.js
# 整个规则关闭 -> 无 Content-Encoding
curl -sI -H "Host: admin.example.com" -H "Accept-Encoding: br" \
  http://127.0.0.1:8080/
```

## `prefer_identity` + 响应缓存

`passthrough`（默认）把客户端 `Accept-Encoding` 原样发给上游，上游的 gzip 响应体会被直接透传，只有上游
返回 identity 时 ingress 才能用上 `br` / `zstd`。`prefer_identity` 则向上游要 identity，由 ingress 选择
最优编码；配合 `backend.cache` 时，identity 响应体只存一份，出缓存时按客户端现场压缩。

<<< @/../examples/compression/prefer-identity.yaml{yaml}

验证：

```bash
ingress validate -c examples/compression/prefer-identity.yaml
```

```bash
curl -sI -H "Host: static.example.com" \
  -H "Accept-Encoding: zstd, br, gzip" \
  http://127.0.0.1:8080/static/main.js
# Content-Encoding: zstd
# Vary: Accept-Encoding
# 第二次请求的访问日志：cache_hit=1 compress=zstd
```

完整字段表、协商规则、头部行为与限制见[压缩指南](../guide/compression.md)。相关：[HTTP 响应缓存](../guide/caching.md)。
