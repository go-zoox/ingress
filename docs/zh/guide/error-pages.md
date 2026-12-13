# 错误页

Ingress 自己产生的错误（路由未命中、上游故障、WAF 拦截、维护模式等）统一走同一套错误页管线，并区分 **「不存在」(404)** 与 **「暂时不可用」(503)** —— 两种情况都返回完整的 HTML 页面，而不是一行纯文本。

## 内置页面

每次安装都自带 **401、403、404、500、502、503、504** 的内置深色 HTML 页面。无需任何配置；当请求由 ingress 自己应答时自动使用。

## 配置

```yaml
error_page_expose_details: false # 默认 false —— 不暴露 host/path/method/reason

error_pages:
  pages:
    "404":
      type: builtin
      title: 页面不存在
      subtitle: 你访问的页面不存在或已移动。
    "401":
      file: ./errors/401.html
    "502":
      type: inline
      body: |
        <!DOCTYPE html>
        <html lang="zh-CN"><head><meta charset="utf-8"><title>502</title></head>
        <body><h1>Bad Gateway</h1><p>上游暂不可用。</p></body></html>
```

| 字段 | 含义 |
| --- | --- |
| `type` | `builtin`（默认）、`file` 或 `inline` |
| `title` / `subtitle` | `type: builtin` 时的文案覆盖 |
| `file` | `type: file` 使用的 HTML 文件；相对路径按配置文件所在目录解析 |
| `body` | `type: inline` 的字面 HTML |

只有 `401`、`403`、`404`、`500`、`502`、`503`、`504` 可以自定义，其它状态码会导致 `ingress validate` 失败。

`error_page_expose_details: true` 会在内置页面上附带请求 Host、Path、Method 以及失败原因。公网环境建议保持 **关闭** —— 原因里可能包含上游服务名与 DNS 解析错误。

### 内容协商

浏览器（`Accept: text/html`）始终拿到 HTML 页面；偏好 JSON 的 API 客户端（`Accept: application/json` 且没有更高优先级的 `text/html`）拿到 `{"status":…,"error":…,"message":…}`。两者出自同一份页面定义。

## 上游失败的状码选择

状态码说明客户端 **为什么** 失败，它由失败类型决定，而不是由规则的 `host_type` 决定：

| 场景 | 状态码 |
| --- | --- |
| 没有任何规则匹配该 `Host`（且未配置 fallback） | **404** |
| 服务名在 DNS 中不存在（NXDOMAIN） | **404** |
| DNS 解析临时失败（超时、SERVFAIL 等） | **503** |
| 连接被拒绝 —— 上游主机/容器未启动或正在重启 | **503** |
| 拨号或响应超时（`request.timeout`） | **504** |
| 其它代理/传输层失败（TLS 握手、响应畸形、插件报错） | **502** |
| 上游自己返回了状态码（例如上游返回 503） | **原样透传** |

最后一行是刻意设计：**ingress 不重写上游响应**。如果上游有自己的维护页或错误体，客户端收到的就是上游的那一份。

### 首字节前自动重试一次

发生在 **任何一个字节到达客户端之前** 的传输层失败会自动重试一次（间隔 100ms），行为对齐 nginx 的 `proxy_next_upstream`。这覆盖最常见的场景：隧道/LB 复位了连接，而其后的上游仍然健康 —— 浏览器导航会直接成功，而不是看到错误页。

重试条件刻意保守：

- 仅 **GET / HEAD** 且无请求体（幂等；POST 永不重放），
- 协议升级（WebSocket/h2c）不重试 —— 升级响应无法重放，
- 不重试 `proxy.HTTPError` 这类刻意的错误响应，也不重试超时（否则客户端要等两倍时间），
- 响应已经开始后不重试，且首次尝试已耗时超过 5s 时不再重试。

被重试的失败仍会记录在访问日志与指标里，因此「重试兜住了」和「上游真的挂了」可以区分开。

协议升级在真正升级成功前按普通请求处理：WebSocket/h2c 请求遇到上游不可达时同样得到映射后的错误页（连接被拒 **503**，其他 **502**）。只有连接已经被 hijack 之后才跳过错误页；客户端主动取消（SSE/流式断开）会被忽略，不渲染页面也不计入上游失败指标。

## 访问日志

以前只输出纯文本体的上游运行时故障，现在会正常输出一条访问日志，带上映射后的状态码以及 `upstream_status=<status>` / `upstream_response_length=-1`，因此会出现在 Admin 的指标与日志筛选里。

以下两个字段只在有信息时出现：

| 字段 | 含义 |
| --- | --- |
| `upstream_attempt=<n>` | 产生本次响应的第几次上游尝试（从 1 开始），只有发生重试时出现（`upstream_attempt=2`） |
| `upstream_error=<kind>` | 失败分类：`connection_reset`、`connection_refused`、`broken_pipe`、`eof`、`timeout`、`dns_not_found`、`dns_error`、`tls_handshake`、`upgrade`、`other` |

进程级计数器通过 Admin API 暴露（`GET /api/v1/metrics/overview` 的 `proxy_upstream` 对象）：`upstream_error_total`、`upstream_retry_total`、`upstream_retry_success_total` 以及按类型计数的 `upstream_connection_reset_total`、`upstream_timeout_total` 等。`upstream_error_total` 上涨而 `upstream_retry_success_total` 也高，说明「链路在抖、重试兜住了」，应该去修上游/LB，而不是改 ingress。

## 排障

- **服务存在却返回 404** —— 检查规则的 `backend.service.name`（或 `host`）能否在 ingress 进程内解析（`getent hosts <name>`），以及请求 `Host` 是否真的命中该规则（先匹配先生效）。
- **返回 503 且页面标题为「Service Unavailable」** —— 上游没有接受连接（容器重启中、`backend.service.port` 配错）或 DNS 临时解析失败。
- **503 且带 `X-Ingress-Maintenance: 1`** —— 这是[维护模式](./maintenance.md)，不是上游故障。
- **502 且原因是 TLS** —— 上游需要 HTTPS（`backend.service.protocol: https`）或证书不受信任。
