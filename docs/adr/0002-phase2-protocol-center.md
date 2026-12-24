# ADR 0002: 阶段 2A 协议中心关键决策

- 状态：已接受
- 日期：2026-12-25
- 关联：[p2 请求引擎文档](../plan/phases/p2-request-engine.md)、[模块边界](../architecture/modules.md)、[架构总览](../architecture/README.md)、[API 文档](../api/README.md)、[进度看板](../plan/progress.md)

## 背景

阶段 0 审计确认的协议相关缺口：协议清单存在 4 份手工列表并发生漂移（`internal/app/upstream.go` 的 `BuildRequest` 大 switch、`tiers.go` 的 `RelayProtocols`、`relaycron.go` 的 `relayAccountProtocols`、`credential_check.go`）；`kiro` 可配置但响应侧不可用且判定分散；内部请求/响应全程 `map[string]any` 无统一结构；缺少统一错误结构与按入站协议的错误形状（`/v1/messages` 的 413 输出 OpenAI 形状）。详见 [p0 审计报告](../plan/phases/p0-audit-report.md) 与 [p2 文档](../plan/phases/p2-request-engine.md) 第 2 节。

阶段 2 分两段推进：**2A 先落协议中心基础**（内部结构、注册表、入站适配器、上游分派注册化、413 错误形状），不切主链路；**2B 再做统一流水线**（接入 `httpsrv`、私有流、取消与分层超时、`request_id` 贯穿、兼容性矩阵），避免一次性重写。

## 决策

### 1. 协议能力矩阵单一来源：`internal/proto/registry.go`

- **决策**：`Capability` 与 `ProtocolDesc` 定义在 `internal/proto/registry.go`，通过 `Register`/`Lookup`/`All` 注册与查询；`RelayProtocols()`、`RelayAccountProtocols()`、`ResponseSideUnsupported()` 均由注册表派生。内置注册 11 个上游/渠道协议（`openai`、`anthropic`、`trae`、`workbuddy`、`qoder`、`doubao`、`kiro`、`gemini-cli`、`qwen-code`、`iflow`、`alipay`）与 3 个入站客户端协议（`openai-chat`、`openai-responses`、`anthropic-messages`）；同名/别名冲突直接 panic。
- **落地**：`internal/app/tiers.go`、`relaycron.go`、`response_proto.go` 改为调用 `proto` 派生函数；`internal/app/protocol_single_source_test.go` 锁定 `RelayProtocols` 数量与成员、`relayAccountProtocols` 顺序与 SQL 字面量、`kiro` 的 `ResponseSideUnsupported` 判定。新增协议只允许改注册表（可拆 `register_*.go`）。

### 2. 统一内部结构与入站适配器：`internal/proto` + `internal/proto/adapters`

- **决策**：`internal/proto` 为纯数据/接口层，提供 `Request`/`Message`/`ContentPart`/`ToolCall`/`ToolResult`/`ToolDef`/`Usage`、`Response`/`Choice`、`StreamFrame`/`StreamAdapter`/`InboundAdapter`/`UpstreamAdapter`、`Error`/`ErrorKind` 及 `Validate`/`ValidateCapabilities`；原始请求保留在 `Request.Raw`，未知字段保留在 `Request.Unknown`，上游原始 usage 保留在 `Usage.Raw`，不静默丢弃。`internal/proto/adapters` 只依赖 `proto` 与标准库，实现 `openai-chat`、`openai-responses`、`anthropic-messages` 三个入站适配器（`Parse`/`Encode`/`EncodeStream`/`EncodeError`）与通用 SSE 编解码（`sse.go`）。
- **边界**：`proto` 不得 import `app`/`httpsrv`/`install`；`adapters` 只依赖 `proto`；`app`/`httpsrv` 可依赖 `proto`。适配器构造函数（`NewOpenAIChatAdapter` 等）暂不自行注册，`ProtocolDesc.NewUpstream`/`NewInbound` 字段已预留。

### 3. 上游请求构建分派注册化：`internal/app/upstream_protocol_registry.go`

- **决策**：`BuildRequest` 不再使用协议 switch，改为清洗内部私有键后查 `upstreamBuildHandlers`（`registerUpstreamBuild` 注册，重复注册 panic）；内置注册 11 个协议处理器；未知协议保留原错误文案，空协议回退 `openai`。
- **一致性约束**：`internal/app/protocol_single_source_test.go` 的 `TestDispatchTablesMatchProtoRegistry` 断言处理器集合、`credentialCheckers` 键集合与 `proto` 中 `RequestSide` 协议集合一致，防止注册表与分派表再次漂移。

### 4. 错误形状按入站协议输出

- **决策**：`proto.Error`/`ErrorKind` 为统一内部错误，`Error.ForClient(protocol)` 按 OpenAI 家族 / Anthropic 家族 / 平台默认给出对外状态码与错误体，且永不输出 `Upstream` 原文，内部错误文案脱敏兜底。`internal/httpsrv/protocol_error.go` 的 `writeProtocolError` 按路径判定形状：`/v1/messages` 及 `/v1/messages/*` → Anthropic，`/v1` 与 `/v1/*` → OpenAI，其余 → 平台形状；`error.type` 经 `normalizeErrorType` 校验归一，非法值按状态码派生。
- **当前范围**：`bodyLimit` 的 413 已切换到 `writeProtocolError`，`request_too_large` 已在 `internal/httpsrv/errcodes.go` 的 `errCodeTable` 登记；`internal/httpsrv/protocol_error_test.go` 锁定 `/v1/messages` 的 413 为 Anthropic 形状且其余路径不回归。其余错误路径由阶段 2B 统一，错误码唯一来源仍遵循 [ADR 0001](0001-phase0-to-phase1-decisions.md) 第 4 条。

### 5. 文档只增不重写

- **决策**：已有阶段计划文档（`docs/plan/phases/*.md`）不重写、不追加进度流水；阶段 2 已落地事实通过新增 ADR 0002、补充 `docs/architecture/modules.md`、`docs/architecture/README.md`、`docs/api/README.md` 与更新 `docs/plan/progress.md` 看板记录；文档只写已验证的代码事实，不写未落地细节。

## 后果

- **正向**：协议清单只有注册表一处来源；`kiro` 等能力判定在选源/入口/管理端共用；上游请求构建可按协议注册扩展；`/v1/messages` 的 413 形状修正；锁定测试防漂移。
- **代价与未完成**：入站适配器尚未接入 `httpsrv` 主链路，`httpsrv` 当前未 import `proto`；`proto` 的 `NewInbound`/`NewUpstream` 尚未挂接内置适配器；统一流式管道、私有流（`qoder`/`gemini-cli`/`doubao`）、取消与分层超时、23 步流水线、兼容性矩阵与 `request_id` 贯穿属于阶段 2B；`scripts/check-modules.sh` 尚未把 `proto`/`adapters` 反向依赖加入 `FORBIDDEN`（见 [modules.md](../architecture/modules.md) 第 3 节）。
- **后续任务**：阶段 2B 完成统一流水线与上述缺口；阶段 3 模型能力、阶段 5 参数转换以 `proto` 注册表为查询入口。

## 备选方案

| 备选 | 未采用原因 |
|---|---|
| 一次性把 `/v1/messages` 与 chat 全量切到新流水线 | 影响全部线上请求，回归面大；违背 ADR 0001 的渐进原则，改为 2A 建基础、2B 切链路 |
| 继续在 `tiers.go`/`relaycron.go` 等维护协议字面量清单 | 漂移已实际发生（审计 A1），必须收口到单一来源 |
| 在 `httpsrv` 内直接实现入站协议解析 | 协议差异散落在接入层，与「差异收敛在适配器」目标冲突 |
| 另建独立错误码/错误包 | 与 ADR 0001 第 4 条冲突；对外错误码仍以 `errCodeTable` 为唯一登记表，`proto.Error` 只做内部载体与形状映射 |

## 兼容性与回滚

- **对外契约**：阶段 2A 不改动路由与正常响应结构；唯一对外可见变化是 `/v1/messages` 的 413 由 OpenAI 形状改为 Anthropic 形状（缺陷修复，已有测试锁定）；错误码语义与 [version-compat.md](../architecture/version-compat.md) 一致。
- **数据**：不涉及数据库迁移。
- **回滚**：`internal/proto` 与 `adapters` 为只增包；`app` 侧派生函数与分派注册表与旧行为等价由单测锁定，回退时移除对 `proto` 的引用并恢复旧实现即可；`protocol_error.go` 仅影响 413 形状，可单独回退到原 `apiErr`/`clientAPIError` 路径。
- **文档**：只增 ADR 与补充章节，不删除已有阶段文档；回滚不需要回滚文档。
