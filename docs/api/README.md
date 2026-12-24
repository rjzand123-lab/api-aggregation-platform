# API 文档入口

> 对应阶段 1 任务 9/14（API 文档）。路由表与错误码表以代码为唯一来源；本文给出分组、入口位置、认证/安全边界与维护规则。
> 兼容性承诺见 [../architecture/version-compat.md](../architecture/version-compat.md)；错误与安全约定见 [../development/README.md](../development/README.md)。

## 1. 入口分组

| 分组 | 路径形态 | 入口 handler | 路由表/代码位置 | 认证与安全 |
|---|---|---|---|---|
| 数据面（OpenAI/Anthropic/Responses 兼容） | `/v1/*` | `Server.handleV1`（`internal/httpsrv/server.go`） | `server.go` 中 `switch route`（约 125–165 行）；鉴权 `v1Auth` | `Authorization: Bearer <API Key>`（`client_keys` 哈希校验）、CORS、来源 IP 快照；写路由由上游语义决定 |
| 用户端 | `/api/user?route=<name>` | `Server.handleUserAPI`（`internal/httpsrv/userapi.go`） | `userHandlers`（`internal/httpsrv/userapi_handlers.go`） | 会话（user）+ 操作方法收口 + CSRF + 账号有效性；`pub` 标注的少数路由匿名 |
| 管理端 | `/api/admin?route=<name>` | `Server.handleAdminAPI`（`internal/httpsrv/adminapi.go`） | `adminHandlers`（`adminapi_handlers.go` 三张分表合并） | 会话（admin）+ CSRF + 写操作强制 POST + 自用模式隐藏路由；`pub: true` 的路由免登录（如 `version`、`login`、`csrf`、`trae_login_callback`） |
| 公开接口 | `/api/public?route=<name>` | `Server.handlePublicAPI`（`internal/httpsrv/adminextra.go`） | `handlePublicExtra` 同文件 | 无需认证；仅返回首页源/模型/价目表与代理节点延迟令牌等公开数据 |
| 开发者认证平台 | `/api/v1/auth/*`、`/api/v1/apps/*` | `handleUserAuthAPI`（`internal/httpsrv/userauth_api.go`）、`handleUserAuthApps`（`internal/httpsrv/userauth_apps.go`） | `server.go` 注册 `/api/v1/auth/`、`/api/v1/apps/` | API Key + HMAC/nonce 签名校验（见 `authVerifyAPIKey`），支持远程认证模式代理 |
| 运维/诊断 | `/healthz`、`/debug/sources`、`/install`、`/ui-scale.css`、静态资源 | `server.go` 注册对应 handler | `/healthz` 返回 db/redis/`db_name`/`config_stale`；`/debug/sources` 仅回环可访问；`/install` 仅未安装时可用 | `/healthz` 无需登录（监控用，DB 或 Redis 异常时返回 503） |
| 静态页面 | `/`、`user/`、`yqapi/`、`static/` | `staticHandler` | `internal/httpsrv/static.go` | 目录托管；`.php` 旧路径被拦截为 404，不暴露源码 |

中间件链（`Server.Handler()`）：`observability.RequestIDMiddleware(recoverPanic(debugCapture(securityHeaders(bodyLimit(mux)))))`；Request ID 中间件包在最外层，先于 panic 兜底拿到并回写 ID。

## 2. `/v1` 数据面

| 路由 | 处理函数 | 说明 |
|---|---|---|
| `POST /v1/chat/completions` | `handleChat(w, r, client, false)` | OpenAI Chat 兼容；选源、协议转换、流式/非流式、计费 |
| `POST /v1/responses` | `handleChat(w, r, client, true)` | OpenAI Responses 兼容 |
| `POST /v1/messages` | `handleAnthropicMessages` | Anthropic Messages 兼容（与 chat 链路仍存在不对称，阶段 2B 收口进行中） |
| `POST /v1/messages/count_tokens` | `handleCountTokens` | Token 估算 |
| `GET /v1/models` | `handleModels` | 模型列表（ID 集合与顺序稳定） |
| `GET /v1/user/balance` | `handleBalance` | DeepSeek 兼容余额形状 |
| `GET /v1/user/quota` | `handleUserQuota` | 额外额度包查询（独立接口，不改 balance 形状） |

- 鉴权：`v1Auth`（`server.go` 约 197 行）校验 API Key，返回 `*app.Client`；失败按 [错误码表](#4-错误体系) 输出。
- 错误信封：流式/非流式差异在 `internal/httpsrv/errorwrite.go` 与 `chat_errbody.go` 处理；对外 `error.type` 统一来自 `errcodes.go` 的 `errCodeTable`。
- **按入站协议输出错误形状**：`/v1/messages` 及 `/v1/messages/*` 输出 Anthropic 形状（顶层 `type: "error"` + `error.type/message`），其余 `/v1/*` 输出 OpenAI 形状（`error.message/type/code`），非 `/v1` 路径保持平台形状；判定与写出集中在 `internal/httpsrv/protocol_error.go`（`writeProtocolError`）。`bodyLimit` 的 413 已走该入口，`request_too_large` 已在 `errCodeTable` 登记（`errcodes.go`）；当前仅 413 已切换，其余错误路径由阶段 2B 统一。测试见 `internal/httpsrv/protocol_error_test.go`。
- 兼容性：`/v1` 为对外协议兼容路径，字段只增不删；上游协议适配在 `internal/app`，不把供应商专有逻辑写进入口层。

## 3. 管理端与用户端

### 3.1 `/api/admin?route=...`

- 分发表：`adminHandlers`、`adminHandlersPart2`、`adminHandlersPart3`（`internal/httpsrv/adminapi_handlers.go`），`assertAdminRoutes()` 要求合并后不少于 100 条路由，防止分表漏合并。
- 安全顺序：未知路由/自用隐藏路由返回**字节级一致**的 404；`pub` 路由在鉴权前分发；其余先校验会话，再校验自用模式隐藏规则，再收口方法（写路由必须 POST，只读性来自 `ro` 标记），再校验 CSRF。新增后台路由必须同时标注 `ro`/`pub` 并登记处理函数。
- 构建身份探针：`/api/admin?route=version`（`pub: true, ro: true`）→ `adminVersion`（`internal/httpsrv/buildinfo.go`），返回 `build`（时间/提交/来源/启动时间/是否 stale）、`routes`（admin/user 路由数）、`hint`；同时响应头附带 `X-Build-Time`/`X-Build-Commit`/`X-Build-Source`（stale 时 `X-Build-Stale: 1`）。详细说明见 [../architecture/version-compat.md](../architecture/version-compat.md)。

### 3.2 `/api/user?route=...`

- 安全顺序（见 `userapi.go` 头部注释，顺序不可随意调换）：自用模式屏蔽 → 路由存在性 → `pub` 公开路由 → 会话 → 方法收口 → CSRF → 账号有效性 → 分发。
- 公开路由（`pub: true`，如登录/注册/找回密码等）在会话校验前分发，均按匿名接口做输入校验与限流（阶段 7 继续加强）。

### 3.3 `/api/public?route=...`

- 无需认证，只返回公开可展示的数据；不得透出内部配置、密钥、上游错误原文或管理端字段。

### 3.4 `/api/v1/auth/*`、`/api/v1/apps/*`

- 面向开发者认证平台：`handleUserAuthAPI` 按 path 分发（register / verify-mfa / login / password-reset 等）并统一做 API Key + HMAC/nonce 校验；`handleUserAuthApps` 处理应用读取接口。
- `UserAuthMode() == "remote"` 时可代理到远端认证服务（`proxyAuthToRemote`）。

## 4. 错误体系

- **唯一来源**：`internal/httpsrv/errcodes.go` 的 `errCodeTable`（`errCodeDoc{Code, Type, Msg}`）；用户端错误码说明通过 `apiErrorDocs()` 从同一张表生成，`errDocHint(typ)` 提供排障提示。
- **不另起第二套**：内部错误码常量（如 `app.CodeUpstreamParam`、`app.CodeUpstreamAuth`）在 `internal/app` 定义，对外映射/登记集中在 `errCodeTable`；新增或调整错误必须先登记再产生（维护约束见 `errcodes.go` 文件头注释）。
- **语义一致**：`error.type` 与 HTTP 状态码语义一致（`errorTypeForStatus` 派生；仅在有更精确语义时显式指定），同一 type 不能挂两个不同状态码。
- **脱敏分层**：管理员请求可返回调试堆栈（调试开关开启时），开发者/用户/API/代理端错误文案脱敏，不暴露内部函数/路径/上游原文（`debugCapture`、`markAdminResponse` 等控制）。

## 5. Request ID 与日志关联

- 头名：`X-Request-Id`（`internal/observability/requestid.go` 的 `HeaderRequestID`）。
- 规则：入口复用客户端传入的合法值（长度 8–64，仅 `[A-Za-z0-9._-]`），否则生成 32 位 hex；写入请求 ctx，并在响应头回写；日志通过统一入口输出 `request_id=`（`observability.Log`，关键路径接入按阶段 1 任务 3 验收）；`request_logs.request_id` 列与索引（`migrate_governance.go`）用于落库关联；`httpsrv/chat.go` 将 ID 转入 app ctx，`logging_requestid_column.go` 负责缺列时降级写入。
- 排查链路：响应头 `X-Request-Id` → 服务日志 `request_id=` → `request_logs.request_id` → 关联的扣费流水。

## 6. 新增/修改接口的维护规则

1. 路由必须登记到对应 handler 表（`userHandlers` / `adminHandlers*` / `handlePublicExtra` / `/v1` 分发），不允许只写 handler 不登记；管理端分表合并后的数量断言不得绕过。
2. 新错误类型先在 `errCodeTable` 登记真实产生点，再在调用点使用；不登记「将来可能用到」的码。
3. 写接口必须 POST 并走 CSRF（`ro` 标记只用于只读路由）；管理端不得只依赖前端权限控制。
4. 不破坏自用模式与未知路由 404 的字节级一致性；不改变现有错误文案结构而不更新错误表与文档。
5. 对外字段/错误语义的破坏性变更按 [version-compat.md](../architecture/version-compat.md) 走 ADR 与迁移窗口。
6. 验收参考：`bash scripts/route-audit.sh`、`bash scripts/user-route-audit.sh`、`bash scripts/security-audit.sh`（已有审计脚本，按脚本用法执行）。
