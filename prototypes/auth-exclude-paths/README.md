# 认证免认证路径（auth.exclude_paths）· 产品原型

Ingress 管理台的静态 HTML 原型：整站开启认证后，按路径豁免认证（健康检查、回调、静态资源、Webhook 等）。

- 纯前端、模拟数据，不连接 ingress 进程；双击 `index.html` 即可打开。
- 沿用控制台现有深色视觉（与 `prototypes/route-copy` 同一套 CSS 基座），便于后续 1:1 落到 React 组件。

## 打开

```bash
# 直接打开
open prototypes/auth-exclude-paths/index.html

# 或本地静态服务器（便于带 hash 深链调试）
cd prototypes/auth-exclude-paths && python3 -m http.server 4173
# http://127.0.0.1:4173/
```

## 原型范围

| 范围 | 说明 |
| --- | --- |
| 路由列表 | 新增「认证」列：认证类型 + `免认证 N` chip；handler/redirect 显示「不适用」 |
| 编辑路由抽屉 | 「认证授权」分区内新增「免认证路径」列表：行内输入、匹配方式、自动推断 chip、上下移、删除 |
| 添加路径 | 弹窗输入 + 匹配方式（自动/精确/前缀/正则）+ 实时预览 + 常用路径 chips |
| 校验 | 回调路径冲突、命中所有路径、重复规则、非法正则、认证类型为空 / 认证已关闭时的 silent no-op 拦截 |
| 试算 | 输入请求路径，判断「免认证 / 需要认证」，并说明命中的规则序号 |
| YAML 预览 | 展示将写入 `ingress.yaml` 的 `auth.exclude_paths` 片段 |
| 保存与发布 | 保存草稿 → 列表摘要与未保存标记 → diff → 模拟 reload 发布 |
| 路由详情 | 配置概览中展示认证类型与免认证路径列表 |

不在原型内：真实 API、表单 schema、拖拽排序（行内 ↑↓ 代替）、认证会话本身。

## 匹配语义（与后端设计一致）

- `match_type: auto`：含正则元字符 `( ) [ ] ^ $ | + ? \` → 正则；结尾 `/` 或 `*` → 前缀；否则精确。
- 列表有序，**首条命中生效**。
- 只匹配 `ctx.Path`（不含 query、大小写敏感）；非规范路径（`//`、`..`、`%2f` 等）不会被豁免。
- 只跳过**认证阶段**：封禁名单、限流、WAF、维护模式、IP 白名单、安全响应头仍执行。
- 空列表 = 全部路径需要认证（与现状一致）。
- OAuth2 / OIDC 回调路径不允许进列表（否则登录闭环断开）；命中所有路径的规则（`/` 前缀、`^.*$` 等）视为等价关闭认证。

## 深链（便于演示/评审）

| URL | 效果 |
| --- | --- |
| `index.html#edit=r2` | 打开 `api.example.com` 的认证分区（5 条合法示例） |
| `index.html#edit=r3` | 打开 `admin.example.com` 的错误示例（回调冲突 / 全匹配 / 非法正则） |
| `index.html#edit=r1` | 打开空态（已启用 Basic 认证，未配置免认证路径） |
| `index.html#detail=r2` | 路由详情 |

r4 为 handler backend，不展示免认证配置。

## 验证

```bash
node --check js/exclude-utils.js
node --check js/mock-data.js
node --check js/app.js
node scripts/smoke.js        # 匹配 / 校验 / YAML 序列化逻辑
node scripts/ui-smoke.mjs    # 无头 chromium + CDP 全流程交互
```

`ui-smoke.mjs` 需要本机有 `chromium` / `chromium-browser` / `google-chrome`（可用 `CHROMIUM_BIN` 指定），默认 CDP 端口 9224（`CDP_PORT` 可改）。

## 落地落点（用户确认原型后）

- 配置结构：`core/service/service.go` 的 `Auth` 增加 `ExcludePaths []AuthExcludePath`；`core/compile.go` / `core/prepare.go` 编译，`core/validate.go` 校验。
- 判定点：`core/build.go` 认证判定处（session 流 + `ValidateAuth` 一起包住），`ctx.Path` + canonical 判断。
- 管理台：`core/admin/web/src/components/config/AuthFormFields.tsx`、`Entities`/`configEntities.ts` 映射；`RuleEntityFormSections.tsx` 的「认证授权」分区。
- 可观测性：access log 增加 `auth_skip=1`。
- 文档 / 示例：`docs/guide/authentication.md`、`examples/authentication/`。

## 文件

```
prototypes/auth-exclude-paths/
├── index.html              # 页面外壳
├── css/app.css             # 深色控制台样式（route-copy 基座 + 本原型扩展）
├── js/exclude-utils.js     # 匹配 / 校验 / YAML（UMD，可被 Node 单测复用）
├── js/mock-data.js         # 模拟路由
├── js/app.js               # 列表 / 抽屉 / 弹窗 / 发布流程
└── scripts/
    ├── smoke.js            # 逻辑冒烟
    └── ui-smoke.mjs        # 交互冒烟（CDP）
```
