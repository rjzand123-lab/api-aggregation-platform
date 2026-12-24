# 分阶段进度看板

> 对应阶段 1 任务 14（进度交接）。最近更新：2026-12-25（阶段 1 完成；阶段 2A 协议中心基础已落地，2B 进行中）。
> 状态口径：✅ 已完成（验收通过）｜🚧 进行中｜⏳ 待开始。阶段验收通过后才能将下一阶段标记为进行中；每次阶段验收后同步更新本看板与对应 pN 文档的验收记录。
> 总路线与依赖见 [总体实施计划](aiapigo-implementation-plan.md) 第九章；阶段 0 现状见 [p0 审计报告](phases/p0-audit-report.md)，计划覆盖核验见 [p0 覆盖核验](phases/p0-coverage-check.md)。

## 1. 总览

| 阶段 | 主题 | 状态 | 文档 | 前置 | 主要产出/备注 |
|---|---|---|---|---|---|
| 0 | 现状全面审计与基线建立 | ✅ 已完成 | [p0-audit-report.md](phases/p0-audit-report.md)、[p0-coverage-check.md](phases/p0-coverage-check.md) | 无 | 现状架构/功能/数据/链路/风险清单、分阶段拆分；p1~p12 文档覆盖核验（3.13 配置中心与第八章八类文档的缺口已在 p1 中补为任务 13/14） |
| 1 | 架构基础与工程治理 | ✅ 已完成 | [p1-architecture-foundation.md](phases/p1-architecture-foundation.md) | 0 | 模块边界与检查、统一配置/日志/Request ID/错误结构、迁移版本表与回滚验证、基础测试与 CI、文档体系、ADR、备份恢复、配置中心版本化、版本兼容基线（15 项任务） |
| 2 | 统一请求引擎与协议中心 | 🚧 进行中 | [p2-request-engine.md](phases/p2-request-engine.md) | 1 | 2A 协议中心基础已完成（协议能力矩阵单一来源、内部结构、入站适配器、上游分派注册化、413 错误形状、ADR 0002）；2B 统一流水线/私有流/取消与分层超时进行中 |
| 3 | 供应商/渠道/账号三层与统一模型中心 | ⏳ 待开始 | [p3-model-provider.md](phases/p3-model-provider.md) | 1 | provider 层、账号持久化身份、统一模型注册与映射表 |
| 4 | 智能调度与会话 | ⏳ 待开始 | [p4-scheduler-session.md](phases/p4-scheduler-session.md) | 3 | 负载均衡、权重、熔断器、主动健康检查、会话粘性与多实例协调 |
| 5 | 上下文与思考参数中心化 | ⏳ 待开始 | [p5-context.md](phases/p5-context.md) | 2 | 统一 Token 估算、裁剪授权与可见化、思考参数/能力探测收口 |
| 6 | 计费/账本/TokenPlan 中心 | ⏳ 待开始 | [p6-billing-tokenplan.md](phases/p6-billing-tokenplan.md) | 1 | 预扣/结算/冲正/幂等/对账、价格版本、整数金额、套餐与权益 |
| 7 | 安全与风控 | ⏳ 待开始 | [p7-security.md](phases/p7-security.md) | 1 | RBAC、IP 管理、异常消费/泄露检测、并发控制、安全测试 |
| 8 | 可观测性与监控日志 | ⏳ 待开始 | [p8-observability.md](phases/p8-observability.md) | 1 | Request ID 诊断链路、指标分位、告警、脱敏 |
| 9 | Worker 与后台管理 | ⏳ 待开始 | [p9-worker-admin.md](phases/p9-worker-admin.md) | 1 | 任务表/重试/死信/手动重跑、后台模块整合 |
| 10 | 单机/多实例高可用 | ⏳ 待开始 | [p10-ha-multiinstance.md](phases/p10-ha-multiinstance.md) | 4/8/9 | 分布式锁、会话共享、配置同步、任务协调 |
| 11 | 插件与开放扩展 | ⏳ 待开始 | [p11-plugin-ext.md](phases/p11-plugin-ext.md) | 10 | 受控插件机制与第三方扩展 |
| 12 | 全面验收与长期维护体系 | ⏳ 待开始 | [p12-acceptance.md](phases/p12-acceptance.md) | 全部 | 全量验收、文档/迁移/备份/兼容性长期维护 |

## 2. 阶段 1 交付摘要（已完成）

阶段 1 目标：建立后续重构的安全底座（模块边界、统一配置/日志/Request ID/错误结构、迁移版本机制、测试与 CI、文档体系、备份恢复）。

- **已交付**：
  - 文档体系 8 类：`docs/architecture/`（总览、模块边界、版本兼容）、`docs/modules/`（索引与模板）、`docs/database/`、`docs/api/`、`docs/product/`、`docs/development/`、`docs/operations/backup-restore.md`、`docs/adr/`（机制 + 0001 阶段 0→1 决策）、本进度看板。
  - 模块依赖检查：`scripts/check-modules.sh`（扫描 `internal/*` 反向依赖与循环依赖，当前仓库实测通过，已接入 `scripts/build.sh` 第 3 步静态检查）。
  - 备份恢复：`docs/operations/backup-restore.md` + `scripts/check-backup.sh`（默认只读检查；`--backup` 显式全量备份并校验 gzip；`--restore-test` 恢复到独立 `*_restore_test` 库并比对表/行数；不执行破坏性操作）。
  - ADR 0001：记录不一次性重写、渐进模块边界、只增不改迁移、统一错误码表沿用 `httpsrv/errcodes.go`、Request ID 透传、配置版本化六项决策。
- **各任务已落地基础**（细项证据与验收记录以 [p1 文档](phases/p1-architecture-foundation.md) 为准）：
  - 统一配置默认值/合法范围与来源（p1 任务 2）：`internal/config/registry.go` 与 `internal/app/settings_registry.go` 已建注册表与范围回退；
  - 统一日志入口与关键路径接入、Request ID 入口中间件与 `request_logs` 落库（p1 任务 3/4）：`internal/observability`（日志/Request ID 中间件）、`httpsrv/server.go` 最外层中间件、`chat.go`/`logging_requestid_column.go` 的 ctx 适配与 `request_logs.request_id` 迁移已加；
  - 统一错误结构映射（p1 任务 5）；
  - 迁移版本表与回滚验证（p1 任务 6/7）：`schema_migrations` 表与 `recordSchemaMigration` 已有；
  - 基础测试基线与 CI 检查（p1 任务 8/11）：`scripts/build.sh` 已接入模块边界检查；
  - 配置中心版本化（p1 任务 13）：`config_versions` 表与 `ConfigVersionRecord`/`ConfigVersionLatest` 已有；
  - 版本号与兼容性基线（p1 任务 15）：`internal/config/version.go` 已定义 `APIVersion`/`CompatPolicy`，构建身份见 `internal/app/buildinfo.go` 与 `/api/admin?route=version`，策略见 `docs/architecture/version-compat.md`。

## 3. 阶段 2 进度说明（进行中）

阶段 2 分两段推进：**2A 协议中心基础**（已完成，不切主链路）与 **2B 统一流水线**（进行中）。任务编号对应 [p2 文档](phases/p2-request-engine.md) 第 3 节任务清单。

- **2A 已完成（证据入口）**：
  - T2.1 内部结构：`internal/proto/` 的 `request.go`、`response.go`、`stream.go`、`error.go`、`validate.go`，单测 `request_test.go`、`error_test.go`、`registry_test.go`；验收 `go test ./internal/proto/...`。
  - T2.2 协议能力矩阵单一来源：`internal/proto/registry.go`（内置 11 个上游/渠道协议 + 3 个入站客户端协议；`RelayProtocols`/`RelayAccountProtocols`/`ResponseSideUnsupported` 由注册表派生）；`internal/app/tiers.go`、`relaycron.go`、`response_proto.go` 改为调用派生函数；锁定测试 `internal/app/protocol_single_source_test.go`。
  - T2.3 入站适配器：`internal/proto/adapters/` 的 `openai_chat.go`、`openai_responses.go`、`anthropic.go`、`sse.go`、`helpers.go` 及单测；尚未接入 `httpsrv` 主链路（2B）。
  - T2.4 上游分派注册化：`internal/app/upstream_protocol_registry.go`（`upstreamBuildHandlers` 11 项注册，重复注册 panic），`upstream.go` 的 `BuildRequest` 只查表；一致性断言 `TestDispatchTablesMatchProtoRegistry`。
  - T2.6 统一错误结构与按入站协议错误形状（部分）：`internal/proto/error.go`（`Error.ForClient` 按 OpenAI/Anthropic/平台三形状且脱敏）；`internal/httpsrv/protocol_error.go` 的 `writeProtocolError` 与 `errcodes.go` 已登记的 `request_too_large`；仅 `bodyLimit` 的 413 已切换，测试 `internal/httpsrv/protocol_error_test.go`；其余错误路径 2B 统一。
  - 文档：`docs/adr/0002-phase2-protocol-center.md`、`docs/architecture/modules.md`（proto 边界与脚本覆盖缺口）、`docs/architecture/README.md`、`docs/api/README.md`。
- **2B 进行中（未完成，未验收）**：
  - T2.5 统一流式管道与私有流（`qoder`/`gemini-cli`/`doubao`）接入统一 guard 与协议转换；
  - T2.7 取消透传与分层超时；
  - T2.8 23 步请求流水线与 `request_id` 贯穿落库/响应头；`httpsrv` 接入 `internal/proto` 与 `adapters`（当前 `httpsrv` 尚未 import `proto`）；
  - T2.9 兼容性测试矩阵与回归基线；
  - 配套：`scripts/check-modules.sh` 尚未把 `proto`/`adapters` 反向依赖加入 `FORBIDDEN`（见 [modules.md](../architecture/modules.md) 第 3 节）。
- **验收口径**：阶段 2 未验收；逐项以 [p2 文档](phases/p2-request-engine.md) 第 6 节测试与验收清单为准。

## 4. 阶段 0 关键结论（交接摘要）

- 单进程 Go 模块化单体、零外部依赖；`internal/app` 与 `internal/httpsrv` 体量大、职责边界弱，协议/模型/计费存在主备两套路径。
- MySQL 约 50 张表（当前代码 DDL 共 52 张）；迁移幂等但缺版本回滚验证；`request_logs` 原无 `request_id`；`balance_logs` 有保留期清理、长期账本为 `balance_audit_logs`。
- 高优先级风险：计费无预扣/幂等、内存队列扣费；多实例协调缺失；部分协议正确性缺口；上下文裁剪未授权；无 RBAC/IP 白名单/泄露检测；告警缺失。
- 详细证据与风险清单见 [p0 审计报告](phases/p0-audit-report.md)。

## 5. 维护约定

- 每阶段开工/验收时更新本表状态与对应 pN 文档；阶段内任务状态若需要跟踪，在对应 pN 文档中逐项记录证据与结论，不在此处堆叠明细。
- 状态变更必须附带验收证据（测试/检查命令与结果、提交或文档位置）；没有证据不标记 ✅。
- 阶段顺序原则上按 0→12 推进；前置阶段未验收前不启动强依赖的阶段（允许只读调研与方案设计）。
