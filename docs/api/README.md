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
| `POST /v1/messages` | `handleAnthropicMessages` | Anthropic Messages 兼容（阶段 2B 已接入统一流水线与 Anthropic 响应侧） |
| `POST /v1/messages/count_tokens` | `handleCountTokens` | Token 估算 |
| `GET /v1/models` | `handleModels` | 模型列表：公共模型 + `upstreams` 明细（阶段 3 已落地），见 §2.1 |
| `GET /v1/user/balance` | `handleBalance` | DeepSeek 兼容余额形状 |
| `GET /v1/user/quota` | `handleUserQuota` | 额外额度包查询（独立接口，不改 balance 形状） |

- 鉴权：`v1Auth`（`server.go` 约 197 行）校验 API Key，返回 `*app.Client`；失败按 [错误码表](#4-错误体系) 输出。
- 错误信封：流式/非流式差异在 `internal/httpsrv/errorwrite.go` 与 `chat_errbody.go` 处理；对外 `error.type` 统一来自 `errcodes.go` 的 `errCodeTable`。
- **按入站协议输出错误形状**：`/v1/messages` 及 `/v1/messages/*` 输出 Anthropic 形状（顶层 `type: "error"` + `error.type/message`），其余 `/v1/*` 输出 OpenAI 形状（`error.message/type/code`），非 `/v1` 路径保持平台形状；判定与写出集中在 `internal/httpsrv/protocol_error.go`（`writeProtocolError`）。`bodyLimit` 的 413 已走该入口，`request_too_large` 已在 `errCodeTable` 登记（`errcodes.go`）；当前仅 413 已切换，其余错误路径由阶段 2B 统一。测试见 `internal/httpsrv/protocol_error_test.go`。
- 兼容性：`/v1` 为对外协议兼容路径，字段只增不删；上游协议适配在 `internal/app`，不把供应商专有逻辑写进入口层。

### 2.1 `/v1/models` 公共模型 + `upstreams`（阶段 3 已落地）

阶段 3 已把 `/v1/models` 从「源引用聚合 + 跨源能力并集」改为**公共模型 + `upstreams` 明细**（实现：`internal/app/models.go`、`models_list_refs.go`、`models_list_row.go`、`models_upstreams.go`；响应由 `internal/httpsrv/server.go` 的 `handleModels` 输出 `{object: "list", data: [...]}`，并保留 `X-Sources`/`X-Models` 响应头）：

- **每行（公共模型）**：`id`、`object`、`created`、`owned_by`、`labels`（`model_meta` 运营标签：`speed_ms`/`is_free`/`vision`/`coding`/`chat`/`coding_ref`/`context_window`/`max_output_tokens` 等）、按需的 `reasoning_effort_levels`、以及 `upstreams` 数组；`auto` 恒为第一行。
- **`upstreams` 每条**对应一个「渠道 × 上游模型」：`upstream_model`，可选 `provider`（供应商展示名，取 `providers.name`，空则 `code`）、`channel`（渠道名）、`channel_id`、`capabilities`（该渠道 × 上游模型的 `EffectiveCapability`，未知键不输出）。
- **顶层 `capabilities` 兼容字段**：仅当全部 upstream 的 `capabilities` 非空且完全一致时输出同一份能力；存在分歧时省略该字段，客户端按 `upstreams` 明细判断（同名模型不同能力互不覆盖）。
- **公共模型名枚举**：按 `model_bindings_source` 三态（默认 `both`）：`new` 仅绑定表 `public_model`；`legacy` 仅 `api_sources.models`（别名替换为对外名）；`both` 为并集（小写去重）。
- **排序**：`auto` 第一 → `prefer`（`coding` 按 `coding_ref` 降序，否则免费优先）→ `speed_ms` → `id`；`vision` 标签取该对外 ID 下任一源声明兜底；速度取 `model_meta` 不变。
- **测试**：`internal/app/models_list_bindings_test.go` 覆盖「两源同公共模型、能力不同 → 两条 upstream 且顶层不输出歧义并集」；`models_list_bindings_test.go` 同时锁定 `both`/`new`/`legacy` 公共模型名枚举。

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

### 3.5 阶段 3 模型中心管理接口（已落地，接口可用；前端页面待补）

阶段 3 管理端按 `/api/admin?route=` 新增 17 个 route（登记在 `internal/httpsrv/adminapi_handlers.go` 的 `adminHandlersPart3`；列表类 `ro: true` 走 GET，其余写操作 POST + CSRF；处理函数在 `internal/httpsrv/admin-providers.go`、`admin-modelcenter.go`、`admin-model-bindings.go`）：

| route | 方法 | 说明 |
|---|---|---|
| `providers_list` | GET（`ro`） | 供应商列表（启用优先、id 升序），返回 `providers` |
| `provider_save` | POST | 新增/更新供应商（`code` 唯一、`name` 必填；`status=0` 即停用） |
| `provider_delete` | POST | 删除供应商：其下无渠道才物理删除，有渠道拒绝并提示停用 |
| `model_definitions_list` | GET（`ro`） | 能力定义列表，可按 `scope`/`model_key` 过滤，返回 `definitions`/`total` |
| `model_definitions_save` | POST | 能力定义新增/更新（`capabilities`/`params` 接受 JSON 值） |
| `model_versions_list` | GET（`ro`） | 模型版本列表，可按 `scope`/`model_key` 过滤，返回 `versions`/`total` |
| `model_versions_save` | POST | 模型版本新增/更新（`capabilities_def_id`/`effective_from/to` 可选） |
| `upstream_models_list` | GET（`ro`） | 上游模型列表，可按 `provider_id`/`channel_id` 过滤，返回 `upstream_models`/`total` |
| `upstream_models_save` | POST | 上游模型新增/更新 |
| `model_bindings_list` | GET（`ro`） | 绑定列表，可按 `public_model`/`channel_id`/`provider_id`/`status`/`limit`/`offset` 过滤，返回 `bindings`/`total` |
| `model_bindings_save` | POST | 绑定新增/更新（套绑定约束；更新未提交 `status` 时保留库中原状态） |
| `model_bindings_delete` | POST | 删除绑定（`id`） |
| `model_capability_snapshots_list` | GET（`ro`） | 能力快照只读查询（`channel_id`/`upstream_model`/`limit`），返回 `snapshots`/`total` |
| `model_price_versions_list` | GET（`ro`） | 价格版本关联列表（`scope`/`model_key`），返回 `price_versions`/`total` |
| `model_price_versions_save` | POST | 价格版本关联新增/更新（阶段 6 计费消费） |
| `accounts_bindings_list` | GET（`ro`） | 账号 → 模型授权视图（`channel_id` 可选），返回 `accounts`/`total`；不含明文密钥 |
| `abilities_rebuild` | POST | 显式重建 `abilities` 索引（保存源不会自动全量重建），返回重建条数 |

既有管理端 route 的扩展（实际名称以 `adminapi_handlers.go` 为准）：

- `sources`（GET, `ro`）：每行新增 `provider_id`/`provider_code`/`provider_name`/`weight`/`connect_timeout_ms`/`max_conns`/`status_reason`/`disabled_at`/`model_map_capability`/`model_bindings`（渠道绑定摘要）；密钥列表的 `key_value` 脱敏为掩码；`source_clone` 一并复制新列与密钥限额列。
- `source_save`（POST）：接受渠道新列（`provider_id`/`weight`/`connect_timeout_ms`/`max_conns`/`status_reason`/`disabled_at`/`model_map_capability`）与 `keys[]` 限额字段（`weight`/`max_concurrency`/`rpm_limit`/`tpm_limit`/`expires_at`）；写入密钥时派生并持久化 `account_key`；限额按 [模型中心文档](../architecture/model-center.md) §7 校验（`max_concurrency=0` 拒绝、`rpm_limit`/`tpm_limit=0` 归一 NULL、`expires_at` 拒绝 0/过去时间）。**保存源不会自动同步 `model_alias_bindings`**；已设置的账号限额无法通过保存源清空回 `NULL`（已知限制）。
- `source_key_list`（POST, `ro`）：返回 `id`/`source_id`/`note`/`enabled`/`account_key`/`weight`/`max_concurrency`/`rpm_limit`/`tpm_limit`/`expires_at`/`status_reason` 与统计，**不返回 `key_value`**。
- `source_keys_reveal`（POST，管理端与用户端各一条）：编辑弹窗专用，按 `source_id` 返回本人/管理员可编辑源的 `keys[{id,key_value}]` 解密原文；列表与查看接口仍只下发脱敏掩码，保存走 `source_save` 按原文加密入库。
- `source_key_test`（POST）：兼容列表脱敏后的掩码或只带 `key_id` 的回传，按 `key_id` 从库取原文后再测试。
- 用户端 `/api/user?route=` 新增 1 个只读 route：`user_model_bindings_list`（GET, `ro`；`internal/httpsrv/user-modelcenter.go`），仅返回本人 `user_id` 名下渠道的绑定与去重排序后的可用公共模型（`bindings`/`models`/`total`），不提供写操作、不暴露其他用户或全局（`channel_id IS NULL`）绑定。

- **安全与脱敏**：新 route 已纳入管理端鉴权（会话 + 写操作强制 POST + CSRF）与用户端会话校验；`internal/httpsrv/admin-modelcenter_test.go` 覆盖路由注册、需登录、用户端只读、供应商删除校验、入参校验、密钥脱敏与掩码按 `key_id` 还原。具体响应字段以代码与测试为准。
- **状态**：接口已落地并测试；**前端页面/控件尚未改造（T3.13 页面待补）**，管理后台静态页面仍使用旧字段。

### 3.6 阶段 4 调度与会话管理接口（阶段 4 实施中）

阶段 4 规划在 `/api/admin?route=` 新增调度与会话管理只读/配置接口（路由与权限以 `internal/httpsrv/adminapi_handlers.go` 最终登记为准）：

- 调度策略配置读取/保存：`dispatch_engine`、`dispatch_strategy`、`dispatch_weight_source`、`dispatch_audit_sample` 与熔断/健康检查相关键（`cb_*`、`dispatch_circuit_enabled`、`dispatch_lease_token`、`dispatch_health_check_enabled`、`dispatch_health_interval`、`dispatch_health_fail_threshold`），写入走现有 settings 校验与权限。
- 熔断状态与手动恢复：按 `scope=provider|channel|account` 与 `id` 查询状态/计数/退避，手动恢复（`manual_override`）；脱敏输出，不返回凭据。
- 主动健康检查状态查询（读 `health_checks` 聚合）。
- 调度审计查询：按 `request_id`/`session_id`/`channel_id`/时间/`limit` 过滤 `dispatch_decisions`，限制最大条数，输出脱敏。
- 会话绑定查询：按会话/用户/渠道过滤 `session_bindings` 与迁移历史，脱敏无凭据。

`request_logs` 新增阶段 4 列：`dispatch_decision_id`（关联 `dispatch_decisions.id`）、`session_id`（归一化会话 ID）、`dispatch_strategy`（生效策略链）；列就绪探测，旧库缺列时自动降级不报错。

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

## 7. 集群探针与扩展

负载均衡使用 `GET /readyz`。启动未完成、数据库或配置的 Redis 不可用、迁移版本不匹配或缺少所需 Worker 心跳时应摘流，检查通过后再接入。`GET /healthz` 仅作进程存活检查。独立 Worker 不监听 HTTP。详见[集群手册](../runbooks/cluster.md)、[任务手册](../runbooks/worker.md)和[插件接入](../plugins/README.md)。
