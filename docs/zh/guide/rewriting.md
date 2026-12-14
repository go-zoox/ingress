# 请求和响应重写

Ingress 为请求和响应提供灵活的重写功能，允许您在转发到后端服务之前修改头、路径、查询参数等。

## 请求重写

请求重写在发送到后端服务之前修改请求。

### 路径重写

使用正则表达式模式重写请求路径：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          path:
            rewrites:
              - ^/api/v1/(.*):/api/v2/$1
              - ^/old:/new
```

重写格式为 `pattern:replacement`：
- `pattern`：要匹配的正则表达式模式
- `replacement`：替换字符串（可以使用捕获组，如 `$1`、`$2`）

#### 路径重写示例

**简单路径重写：**
```yaml
request:
  path:
    rewrites:
      - ^/api:/v2/api
```

**带捕获组的路径重写：**
```yaml
request:
  path:
    rewrites:
      - ^/api/v1/(.*):/api/v2/$1
```

这将 `/api/v1/users` 重写为 `/api/v2/users`。

**多个路径重写：**
```yaml
request:
  path:
    rewrites:
      - ^/ip3/(.*):/$1
      - ^/ip2:/ip
```

重写按顺序应用。使用第一个匹配的重写。

### Host 头重写

**`backend.service.mode`**（及兼容的 **`backend.mode`**）见 [配置参考](/zh/guide/configuration) 中的规则 · `backend` 字段表。

发往上游的 `Host` 由两层决定：

1. **`service.request.host.rewrite`**：可选。显式设为 `true` 或 `false` 时**始终**优先于 **`service.mode`** / **`backend.mode`**。
2. **未写 `rewrite` 时由 `service.mode` 决定**（`service.mode` 为空时回退 **`backend.mode`**）：
   - **`internal`**（默认）：保留客户端 `Host`。
   - **`external`**：将 `Host` 设为上联 `service` 的主机名（非标准端口时含端口）。适用于反代第三方、公网源站等依赖正确 `Host` 的场景。

全局 **fallback**：无规则匹配时，若未配置 `rewrite`，仍会将对 fallback 的 `Host` 对齐到回退服务；仅在需要保留客户端 `Host` 时设置 `fallback.service.request.host.rewrite: false`。

显式 `rewrite` 示例：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          host:
            rewrite: true
```

反代公网 HTTPS 源站时在 **`service`** 下写 **`mode: external`**：

```yaml
rules:
  - host: mirror.example.com
    backend:
      service:
        mode: external
        protocol: https
        name: upstream.example.org
        # https 可省略 port，默认为 443
```

更完整的可运行示例（**`internal`** 上联、**`service.mode: external`** HTTPS 反代与 **handler** 路径）见 **`examples/advanced/service-mode-external-mixed.yaml`**。

`rewrite: true` 时的 `Host` 与用于连接上游的 `service.Host()` 一致（含端口省略规则）。

### 头修改

添加或修改请求头：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          headers:
            X-Custom-Header: value
            X-User-ID: "12345"
```

头会被添加或覆盖。常见用例：
- 添加认证头
- 传递用户信息
- 为后端服务设置自定义头

值是**字面量**：没有变量模板（`$remote_addr` 之类会原样发送，不会被展开）。另外 `X-Forwarded-Proto`、`X-Forwarded-Host`、`X-Forwarded-Port`、`X-Forwarded-For`、`X-Real-IP` 是 ingress 在应用 `request.headers` **之后**自动生成的，不要用这个 map 伪造或修正它们——要把它们挡在上游之外，请用下文的 [`request.headers_remove`](#删除请求头)。

### 删除请求头

用 `request.headers_remove` 在转发前删除请求头。列表里只写头**名称**（不写值），名称匹配**不区分大小写**：

```yaml
rules:
  - host: untrusted.example.com
    backend:
      service:
        name: legacy-app
        port: 8080
        request:
          headers_remove:
            - X-Forwarded-For
            - X-Real-IP
            - True-Client-IP
            - Forwarded
```

删除不存在的头是空操作。同一个作用域内，某个头不能既出现在 `request.headers` 又出现在 `request.headers_remove`；`Host` 不允许删除（请用 `request.host.rewrite` 或 `service.mode: external`）；非法名称或重复名称（不区分大小写）会让 `ingress validate` 失败。

#### 为什么执行顺序很关键

`headers_remove` 是**请求离开 ingress 前的最后一步**，在 HTTP transport 层执行；此时其他环节已经把头准备好了：

```text
客户端请求
  │
  ├─ request.headers                 设置 / 覆盖请求头
  │
  ├─ go-zoox/proxy                   清理 hop-by-hop 头、
  │                                  设置 X-Real-IP、
  │                                  生成 X-Forwarded-Proto / -Host / -Port / -Target、
  │                                  按 proxy.trust_proxy 处理 X-Forwarded-For
  │
  ├─ request.headers_remove           删除请求头（transport 层，最后一步）
  │
  ▼
上游
```

代理是在 `request.headers`、`OnRequest` 钩子和插件之后才写入这些转发头的，所以**只有 `headers_remove` 能把它们挡在上游之外**。

#### 上游实际看到什么：`X-Forwarded-For` 与 `proxy.trust_proxy`

生成的转发头并不都一样：`X-Real-IP` 取自 ingress 解析出的客户端地址；`X-Forwarded-Proto` / `-Host` / `-Port` / `-Target` 描述 ingress 视角下的请求——当 `trust_proxy: true` 且入站带了 `X-Forwarded-Proto` / `-Host` / `-Port` 时，ingress 会沿用入站值。`X-Forwarded-For` 则取决于入站请求：

| 入站请求 | `proxy.trust_proxy: false`（默认） | `proxy.trust_proxy: true` |
|----------|--------------------------------------|---------------------------|
| 没有 `X-Forwarded-For` | 单个客户端 IP（如 `203.0.113.10`） | 单个客户端 IP |
| 带了合法 IP 的 `X-Forwarded-For`（包括重复的多行） | 原样透传 | 原样透传，不追加客户端 IP |
| `X-Forwarded-For` 首段不是 IP（如 `unknown, 203.0.113.10`） | 覆盖为客户端 IP | 入站值 + `, ` + 客户端 IP |
| 只有 `X-Real-IP` / `True-Client-IP`，没有 `X-Forwarded-For` | 不生成 `X-Forwarded-For` | 不生成 `X-Forwarded-For` |
| 其他头（如 `Forwarded`） | 原样透传 | 原样透传 |

「原样透传」不是偶然：ingress 在请求早期会把客户端提供的转发头（`X-Forwarded-For`、`X-Real-IP`、`True-Client-IP`）当作客户端地址，而 `go-zoox/proxy` 只有在能把它解析成 `host:port` 时才会写 `X-Forwarded-For`——因此可解析的入站 `X-Forwarded-For`（包括重复行）会原样转发，入站带 `X-Real-IP` / `True-Client-IP` 时则不会生成 `X-Forwarded-For`。**不要把 `proxy.trust_proxy` 当成消毒手段**；如果上游不能收到这些头，就把它们写进 `headers_remove`。

`proxy.trust_proxy` 的完整说明见[配置参考](/zh/guide/configuration#proxy-proxy)，`Accept-Encoding` 的交互见[静态资源压缩](/zh/guide/compression)。

#### 生效位置

可以写在 host 级后端（`rules[].backend.service.request.headers_remove`）、路径级后端（`rules[].paths[].backend.service.request.headers_remove`）和兜底后端（`fallback.service.request.headers_remove`）。路径级 `backend.service` 会**整体替换** host 级后端而不是合并，所以两处都希望删除时，路径级后端必须重复写：

```yaml
rules:
  - host: app.example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          headers_remove: ["X-Forwarded-For", "X-Real-IP"]
    paths:
      - path: /api
        strip_prefix: true
        backend:
          service:
            name: api-service
            port: 8080
            request:
              headers_remove:     # 必须重复：路径级后端会替换规则级后端
                - X-Forwarded-For
                - X-Real-IP
```

#### 交互与限制

- **hop-by-hop 头**（`Connection`、`Keep-Alive`、`TE`、`Upgrade`、`Transfer-Encoding`、`Proxy-*` 等）：可以写进列表，但代理本来就会删掉，写了没有效果。
- **响应缓存（`backend.cache`）**：缓存键 / 指纹在代理转发之前从入站请求计算，因此即使 `headers_remove` 删掉了某个头，它在 `key_headers` 里仍参与缓存键；`headers_remove` 只改变上游收到的内容。
- **压缩（`Accept-Encoding`）**：默认 `compression.upstream_accept_encoding: passthrough` 会把客户端的 `Accept-Encoding` 原样发给上游，上游可能返回压缩响应。删除 `Accept-Encoding` 可让上游返回 identity，由 ingress 自己协商并压缩静态资源（见[静态资源压缩](/zh/guide/compression)）。`prefer_identity` 会在 ingress 的 `OnRequest` 钩子里提前设置 `Accept-Encoding: identity`，而 `headers_remove` 在其后执行，所以把 `Accept-Encoding` 写进删除列表会生效（上游完全收不到 `Accept-Encoding`）。
- **正向代理（`rules[].connect_proxy`）**：不生效。这类请求走独立的 transport，`headers_remove` 不会影响它们。
- **代理重试**：每次向上游发起尝试（包括首字节前的那次重试）都会重新执行删除。

### 查询参数修改

添加或修改查询参数：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          query:
            api_key: secret-key
            version: v2
```

查询参数会被添加到请求中。如果参数已存在，可能会被覆盖。

### 请求延迟

在转发请求之前添加延迟：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          delay: 100  # 延迟（毫秒）
```

用于：
- 速率限制模拟
- 测试超时行为
- 限制请求

### 请求超时

为后端请求设置超时：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          timeout: 30  # 超时（秒）
```

如果后端在超时内没有响应，请求将失败。

## 响应重写

响应重写在发送到客户端之前修改响应。

### 响应头修改

修改响应头：

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        response:
          headers:
            X-Custom-Header: value
            Cache-Control: no-cache
```

常见用例：
- 添加安全头
- 修改缓存头
- 为客户端添加自定义头

## 完整重写示例

```yaml
rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
        request:
          host:
            rewrite: true
          path:
            rewrites:
              - ^/api/v1/(.*):/api/v2/$1
          headers:
            X-Custom-Header: value
          query:
            version: v2
          delay: 0
          timeout: 30
        response:
          headers:
            X-Response-Header: value
```

## 使用正则表达式的路径重写

### 捕获组

在路径重写中使用捕获组：

```yaml
request:
  path:
    rewrites:
      - ^/api/v1/([^/]+)/(.*):/api/v2/$1/$2
```

这捕获两个组并重新排序它们。

### 复杂路径重写

```yaml
rules:
  - host: httpbin.example.work
    backend:
      service:
        mode: external
        protocol: https
        name: httpbin.zcorky.com
        request:
          path:
            rewrites:
              - ^/ip3/(.*):/$1
              - ^/ip2:/ip
    paths:
      - path: /httpbin.org
        backend:
          service:
            mode: external
            protocol: https
            name: httpbin.org
            request:
              path:
                rewrites:
                  - ^/httpbin.org/(.*):/$1
```

## 最佳实践

1. **测试重写模式**：验证正则表达式模式按预期匹配
2. **顺序很重要**：将更具体的重写放在通用重写之前
3. **使用捕获组**：利用正则表达式捕获组进行灵活重写
4. **保留重要头**：注意不要覆盖关键头
5. **记录重写**：记录复杂的重写规则以便维护
6. **监控影响**：监控重写如何影响后端服务

## 常见用例

### API 版本迁移

```yaml
request:
  path:
    rewrites:
      - ^/api/v1/(.*):/api/v2/$1
```

### 路径规范化

```yaml
request:
  path:
    rewrites:
      - ^/old-path/(.*):/new-path/$1
```

### 添加认证头

```yaml
request:
  headers:
    Authorization: Bearer token-here
```

### 设置协议信息

`X-Forwarded-Proto`、`X-Forwarded-Host`、`X-Forwarded-Port`、`X-Forwarded-For`、`X-Real-IP` 都是 ingress 在代理过程中（应用 `request.headers` **之后**）自动生成的，写在 `request.headers` 里不会改变上游收到什么。这些值同样是**字面量**：没有变量模板，`$remote_addr` 之类会原样转发而不会被展开。

如果上游需要协议 / 对端提示，请用带字面量值的自定义头；如果上游完全不能收到 ingress 生成的转发头，请用 [`request.headers_remove`](#删除请求头) 删除。

## 故障排除

### 重写不工作

- 验证正则表达式模式是否匹配路径
- 检查重写顺序（第一个匹配获胜）
- 确保重写语法正确（`pattern:replacement`）
- 单独测试正则表达式模式

### 头未设置

- 验证头名称是否正确
- 检查头值中的拼写错误
- 确保头在正确的部分（请求 vs 响应）

### 路径重写问题

- 使用正则表达式测试器测试正则表达式模式
- 验证捕获组引用（`$1`、`$2` 等）
- 检查特殊字符的转义问题
