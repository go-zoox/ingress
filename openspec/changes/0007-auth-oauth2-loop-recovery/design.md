# design: 0007-auth-oauth2-loop-recovery

## 状态机（`beginOAuth2Login` / `handleOAuth2Callback`）

```
未认证页面请求 N
  └─ checkOAuth2LoopBreaker：非导航 → 直接开始登录（不计数）
       ├─ 计数 <= max_redirects → 302 提供方 authorize
       └─ 计数 > max_redirects
            ├─ 无 loop_trip 标记 → 恢复：删 gsession、清 flow cookie、写 loop_trip(300s)、计数清零、
            │                     record loop_recovered，302 回原页面（X-Ingress-Auth-Recover: 1）
            └─ 有 loop_trip 标记 → record loop_breaker，401 错误页（X-Ingress-Auth-Loop: 1）
```

回调 C：
```
缺 code/state 或 ?error=  → callback_incomplete 指标/日志 → 清理流程 cookie → 重新登录（302 authorize）
state 在流程表找不到       → state_miss 指标/日志       → 删除 gsession + flow cookie → 重新登录
  └─ 重新登录前若存在 loop_trip：直接返回最终错误 → 401 页（避免无穷重启）
token/user 交换失败        → 401（保留 flow，刷新可重试；code 已兑换则重新登录）
```

## cookie 设计

| cookie | 内容 | 属性 | 生命周期 | 说明 |
|---|---|---|---|---|
| `ingress_oauth2_bounce` | base64(`{count,first_ts}`) | HttpOnly, Lax, Secure(https) | 600s | 独立于 gsession，避免受 session 超限/密钥不一致影响；旧 session key `ingress_oauth2_bounce` 仅读兼容 |
| `ingress_oauth2_loop_trip` | `1` | HttpOnly, Lax, Secure(https) | 300s | 阶段标记：自动恢复已发生，下一次触发即报页 |
| `ingress_oauth2_flow` | 流程表（0006） | HttpOnly, Lax, Secure(https) | 300s | 沿用 |
| `gsession` | zoox 加密会话 | zoox 默认 | 7d | 恢复时只删除一次（`Max-Age=0`） |

计数器用 base64 JSON 而非 session：session cookie 正是在故障场景（超限被丢弃、副本密钥不一致）中最先坏掉的，
把「熔断计数」放进去等于让熔断依赖它要保护的东西。

## 导航判定

`isOAuth2BrowserNavigation(req)`：
1. 方法必须 GET/HEAD；
2. `Sec-Fetch-Dest` 存在 → 必须为 `document`；
3. 否则 `Sec-Fetch-Mode` 存在 → 必须为 `navigate`；
4. 否则回退 `Accept` 含 `text/html`、不含 `application/json`，且路径不是静态资源
   （favicon/robots/manifest/apple-touch/browserconfig + 常见图片/字体/媒体/脚本/样式/JSON/txt 扩展名）。

该判定同时用于「计数」与「触发」，因此 API/子资源既不加计数也不触发；`Sec-Fetch-*` 由浏览器自动发送，
客户端无法伪造绕过（伪造也只能少计数，不可能制造误报）。

## 阈值

- `max_redirects` 默认 **6**：正常登录只产生 1 次「302 到提供方」，6 次允许一次慢速导航/双击/重试的余量；
  第 7 次才进入恢复阶段。相比 v1.26.1 的 3 次（且含子资源）显著降低误报。
- `window_seconds` 默认 **60**，过期后自动重置。
- 恢复阶段计数器清零（`loop_trip` 保证不会无限恢复）：最坏情况是 2×max_redirects 次跳转后停止。

## 与旧 `r1.` 重试的关系

`r1.` 需要「回调被处理」才能发现 state 丢失，而循环场景里回调往往根本没进 ingress；同时它会把 state
前缀/查询串污染到登录 URL。本变更统一为「回调失败 → 重新登录」，并删除 `r1.` 与
`/?_ingress_oauth2_retry=1`。OIDC 会话流复用同一套实现。

## 实现落点

- `core/service/auth_oauth2_loop_breaker.go`：计数/恢复/页面错误/导航判定。
- `core/service/auth_oauth2.go`：`beginOAuth2Login`、`handleOAuth2Callback`、`recoverOAuth2StaleState`、
  `restartOAuth2Login`、`completeOAuth2Login`。
- `core/service/auth_oauth2_metrics.go`：新增 3 个指标。
- `core/build.go`：`Recover` → 302 + `X-Ingress-Auth-Recover`；最终 → 401 + `X-Ingress-Auth-Loop`。
- `core/auth_loop_page.go`：恢复页文案更新（仅在自动恢复后仍失败时出现）。
- `core/validate_auth_ratelimit.go`：负值校验、默认值注释。
- 测试：`core/service/auth_oauth2_loop_breaker_test.go`、`auth_oauth2_session_test.go`、
  `core/build_auth_loop_test.go`、`core/build_test.go`。

## 风险

- 回调缺参从 401 改为 302：对依赖 401 状态做监控的部署需调整（文档说明）。
- 阈值提高后极端循环最多多跳几次才停止（6 次/窗口，仍远小于事故中的 49 次/分）。
- 恢复会删除 gsession：同一浏览器其它标签页在途登录失效并重新登录一次，可接受。
- 依赖 `Sec-Fetch-*` 的判定对老客户端回退到 `Accept` 启发式；非浏览器客户端（curl 等）不会被熔断。
