# 请求头删除示例

示例源文件位于 [`examples/headers-remove/`](https://github.com/go-zoox/ingress/tree/master/examples/headers-remove)。

`request.headers_remove` 在请求离开 ingress 前的最后一步删除出站请求头——此时 `request.headers` 已应用，
`go-zoox/proxy` 也已生成 `X-Forwarded-*` / `X-Real-IP`。执行顺序保证与 `X-Forwarded-For` +
`proxy.trust_proxy` 对应表见[重写指南 → 删除请求头](/zh/guide/rewriting#删除请求头)。

## 为不可信上游删除转发头

路由 A 删除了 ingress 生成的转发头（`X-Forwarded-For` / `-Proto` / `-Host` / `-Port` / `-Target`、
`X-Real-IP`）以及客户端自带的变体（`True-Client-IP`、`Forwarded`）。`trust_proxy` 保持默认值：它只决定
这些头如何生成，并不清洗客户端传入的值。

<<< @/../examples/headers-remove/ingress.yaml{yaml}

校验配置，并配合 httpbin 风格的 echo 上游运行：

```bash
ingress validate -c examples/headers-remove/ingress.yaml

# docker run --rm -p 9000:80 kennethreitz/httpbin
ingress run -c examples/headers-remove/ingress.yaml

curl -s -H "Host: untrusted-upstream.example.com" \
  -H "X-Forwarded-For: 198.51.100.7" \
  -H "X-Real-IP: 198.51.100.7" \
  http://127.0.0.1:8080/headers
# echo 结果：没有 X-Forwarded-* / X-Real-IP / Forwarded / True-Client-IP
```

## 路径级后端会替换规则级后端

路由 B 在规则级配置了 `headers_remove`，并在 `/api` 路径级后端重复了一遍——因为路径级
`backend.service` 会**替换**host 级后端而不是与之合并。`/public` 路径没有删除列表，因此和普通路由一样
转发 ingress 生成的转发头：

```bash
curl -s -H "Host: app.example.com" http://127.0.0.1:8080/public/headers
# echo 结果：带 X-Forwarded-Proto / -Host / -Port（该路径未删除任何头）

curl -s -H "Host: app.example.com" \
  -H "X-Forwarded-For: 198.51.100.7" \
  http://127.0.0.1:8080/api/headers
# echo 结果：没有 X-Forwarded-For（路径级重复的删除列表生效）
```

相关：[`proxy.trust_proxy`](/zh/guide/configuration#代理proxy)、
[静态资源压缩](/zh/guide/compression) 中的 `Accept-Encoding` 交互。
