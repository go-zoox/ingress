# change: 0007-auth-oauth2-loop-recovery（OAuth2 授权循环：恢复重试 + 回调重新登录）

## 为什么

0006 在 v1.26.1 落地了授权循环熔断，但上线后用户反馈两个问题（2026-12-11 生产截图与日志）：

1. **直接访问/刷新 `/oauth2/callback`（无 `code`/`state`）返回 401 页面**。对页面导航来说这是死胡同：
   没有 `code` 说明本次登录没完成，正确行为是**重新发起登录**，而不是把用户钉在 401 上。
2. **「SSO 登录未能建立会话（OAuth2 授权循环已熔断）」出现得太频繁、像误报**。v1.26.1 的实现：
   - 熔断阈值 `max_redirects: 3`，且**统计所有请求**（包括 401 页面的 favicon、JS/CSS 等子资源）——
     用户刷新两次就可能被熔断；
   - 熔断后直接 401 死页，没有任何自动恢复动作，用户只能「清 cookie」；
   - 页面文案与实际状态不符（很多场景只是一次 cookie 状态不一致，清 cookie 即可恢复，页面却像永久故障）。

根本原因分层：

- **产品缺陷（v1.26.1）**：回调缺参返回 401、熔断后无恢复、资源请求计入熔断、阈值过低。
- **可观测性缺陷**：无法区分「本次只是缺 code」/「state 丢失」/「提供方错误」，也没有恢复/重试指标。
- **配置/部署诱因（不作为本变更主因，但文档需引导）**：例如规则缺少 `oauth2.base_url` 导致用户被送到
  错误的登录站点，回调回来不带 `code`/`state`；多副本 `secret_key` 不一致导致 cookie 无法解密。这些会持续
  产生「回调失败 → 重新登录 → 再失败」，必须由熔断的**两阶段恢复**兜底并给出可读日志。

## 做什么

- `/oauth2/callback` 收到缺 `code`/`state`、提供方 `?error=`、或 state 在流程表中找不到（cookie 丢失/来自
  其它副本）时：记录结构化日志与指标，**清理过期会话/流程 cookie 并重新发起登录**（302 到提供方），不再 401。
- 移除 v1.22.1 的 `r1.` 一次性重试标记与 `/?_ingress_oauth2_retry=1` 跳转（它与新的「重新登录」语义重复，
  且会污染 state/查询串）。
- 熔断改为**两阶段**：
  1. 达到阈值后的**第一次**触发 = 自动恢复：删除坏 session cookie、丢弃 flow cookie、写短时 `loop_trip`
     标记，然后 302 回原页面（`X-Ingress-Auth-Recover: 1`）重试一次，计数器清零；
  2. 重试仍失败（再次触发且 `loop_trip` 存在）= 最终 401 错误页（`X-Ingress-Auth-Loop: 1`），文案说明
     「已自动清理并重试一次仍未成功，请稍后重试/联系管理员」。
- 熔断**只统计顶层浏览器导航**（`Sec-Fetch-Dest: document` / `Sec-Fetch-Mode: navigate` / HTML `Accept`），
  子资源与 API/JSON 请求不消耗预算、也不触发熔断。
- 默认阈值提高：`max_redirects: 6`、`window_seconds: 60`（正常登录只跳 1 次，6 次留足重试/慢速导航余量）。
  配置键兼容（`auth.oauth2.loop_breaker.*` 不变，`enabled: false` 可关闭）。
- 新增指标与日志：`oauth2_loop_recovered_total`、`oauth2_callback_incomplete_total`、
  `oauth2_login_restart_total`，并在回调路径记录 `auth.oauth2.callback_incomplete` /
  `auth.oauth2.login_restart` 结构化日志（含 host / reason）。
- 文档：EN/ZH `authentication.md` 重写「CSRF state 丢失」「授权循环熔断与排障」，更新排障日志表；
  `AGENTS.md` 更新实现说明与运维口径。其余相关变更（flow cookie、session 体积预算）沿用 0006。

## 不做什么

- 不改变 OAuth2/OIDC 协议本身、不引入服务端 session 存储、不引入 sticky session 要求。
- 不自动修复提供方侧配置（client 注册、`redirect_url`、`base_url`），只在文档中给出排查指引。
- 不改变 `error_pages` 的定制机制：恢复页仍走通用 `error_pages` 模板与 `expose_details`。

## 影响面

- 行为：回调缺参/过期/提供方错误从 401 变为 302 重新登录；熔断从「3 次即 401」变为「6 次自动恢复一次，
  再失败才 401」。
- 指标/日志：新增 3 个指标与 2 类结构化日志；`X-Ingress-Auth-Recover` 新响应头。
- 兼容性：配置键不变；旧 `r1.` 查询参数/ cookie 不再被识别（残留参数无副作用）；
  升级后不需要迁移，in-flight 登录最坏情况重新登录一次。

## 验收

- `/oauth2/callback`（无 code/state）→ 302 到提供方 `/authorize`，指标 `oauth2_callback_incomplete_total` +1。
- 连续未认证导航：前 6 次 302 到提供方；第 7 次 → 自动恢复 302（`X-Ingress-Auth-Recover: 1`，删除 gsession、
  写 loop_trip、计数清零）；重试再次失败 → 401（`X-Ingress-Auth-Loop: 1`，页面含「自动清理/重试」文案）。
- favicon/API 请求不计数、不触发熔断。
- `go test ./core/ ./core/service/` 通过；`docs/guide/authentication.md` 与 `docs/zh/guide/authentication.md` 同步。
