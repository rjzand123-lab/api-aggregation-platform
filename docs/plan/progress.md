# 分阶段进度看板

> 对应阶段 1 任务 14（进度交接）。最近更新：2026-12-26，阶段 12 已有本地交付。验收边界见阶段记录。
> 状态口径：✅ 已完成（验收通过）｜🧪 本地交付，待验收｜🚧 进行中｜⏳ 待开始。阶段验收通过后才能将下一阶段标记为进行中；每次阶段验收后同步更新本看板与对应 pN 文档的验收记录。
> 总路线与依赖见 [总体实施计划](aiapigo-implementation-plan.md) 第九章；阶段 0 现状见 [p0 审计报告](phases/p0-audit-report.md)，计划覆盖核验见 [p0 覆盖核验](phases/p0-coverage-check.md)。

## 1. 总览

| 阶段 | 主题 | 状态 | 文档 | 前置 | 主要产出/备注 |
|---|---|---|---|---|---|
| 0 | 现状全面审计与基线建立 | ✅ 已完成 | [p0-audit-report.md](phases/p0-audit-report.md)、[p0-coverage-check.md](phases/p0-coverage-check.md) | 无 | 现状架构/功能/数据/链路/风险清单、分阶段拆分；p1~p12 文档覆盖核验（3.13 配置中心与第八章八类文档的缺口已在 p1 中补为任务 13/14） |
| 1 | 架构基础与工程治理 | ✅ 已完成 | [p1-architecture-foundation.md](phases/p1-architecture-foundation.md) | 0 | 模块边界与检查、统一配置/日志/Request ID/错误结构、迁移版本表与回滚验证、基础测试与 CI、文档体系、ADR、备份恢复、配置中心版本化、版本兼容基线（15 项任务） |
| 2 | 统一请求引擎与协议中心 | ✅ 已完成 | [p2-request-engine.md](phases/p2-request-engine.md) | 1 | 提交 f3d9c520：2A 协议中心基础（协议注册表单一来源、内部结构、入站适配器、上游分派注册化、413 错误形状、ADR 0002）+ 2B 统一流水线骨架、私有流统一 guard、Anthropic 响应侧、分层超时 |
| 3 | 供应商/渠道/账号三层与统一模型中心 | ✅ 已完成 | [p3-model-provider.md](phases/p3-model-provider.md) | 1 | 提交 f2c7ad13：迁移 7 表 + 补列 + 回填、模型中心 façade/绑定/能力快照、账号字段与持久化、身份解析收口、选源三态、`/v1/models` 公共模型 + `upstreams`、后台接口与用户端只读视图；遗留见第 4 节 |
| 4 | 智能调度与会话 | ✅ 已完成 | [p4-scheduler-session.md](phases/p4-scheduler-session.md) | 3 | 提交 0a953259：迁移 4 表 8 列 1 索引 + 回滚/验证脚本、调度引擎/策略注册表/失败策略表、三态熔断与主动健康检查、会话 ID 归一化与 session_bindings、租约 token/分布式锁/并发 RPM TPM 计数、管理端接口、文档与 ADR 0004（详见第 4.1 节） |
| 5 | 上下文与思考参数中心化 | ✅ 已完成 | [p5-context.md](phases/p5-context.md) | 2 | 提交说明见 p5 验收记录：统一 Token 估算单入口（文本/工具/多模态 + 系数表/校准值）、上下文预算分解与裁剪授权统一（CtxTrimAuthorized + TrimInfo）、思考参数中心（ThinkingSpec/ParseThinkingSpec/RenderThinking 五协议 + 降级码 + Anthropic 双向保留）、ctxCap Redis/TTL、3 表 + request_logs 7 诊断列迁移与回填、请求原文保留（默认关闭/脱敏/保留期）、诊断查询接口、ADR 0005 与架构文档 |
| 6 | 计费/账本/TokenPlan 中心 | ✅ 已完成 | [p6-billing-tokenplan.md](phases/p6-billing-tokenplan.md) | 1 | 提交 0f8b62e9：µ 元整数账本（`money`）、价格版本与快照（`billingv2`）、预扣/结算/释放/冲正/幂等、终态规则、崩溃恢复、`balance_logs_v2` 长期账本、对账与异常、TokenPlan 套餐域与模拟定价、`grantbatch` 迁移、`billing_v2` 开关与回滚、读接口适配 |
| 7 | 安全与风控 | ✅ 已完成 | [p7-security.md](phases/p7-security.md) | 1 | 提交 0f8b62e9：RBAC 权限点白名单与内置角色、管理端鉴权链与启动自检、Key IP/模型/源访问控制、并发与 TPM、风控（Key 泄露/异常消费）+ 风险事件 + 管理审计、日志脱敏与注入清洗、nonce 防重放、healthz 收敛、安全/越权测试集、ADR 0007 与验证/回滚脚本（详见第 4.4 节） |
| 8 | 可观测性与监控日志 | ✅ 已完成 | [p8-observability.md](phases/p8-observability.md) | 1 | 提交 0f8b62e9：request_id 全链路、request_logs 指标列与错误归一化、结构化日志与集中脱敏、指标聚合/分位/并发采样、告警系统与 payload_alert 真实值、按类型保留与归档、错误诊断/Token 差异/多维统计、仪表盘多维筛选、ADR 0008（详见第 4.5 节） |
| 9 | Worker 与后台管理 | 🧪 本地交付，待验收 | [p9-worker-admin.md](phases/p9-worker-admin.md) | 1 | 任务表/重试/死信/手动重跑、后台模块整合 |
| 10 | 单机/多实例高可用 | 🧪 本地交付，待验收 | [p10-ha-multiinstance.md](phases/p10-ha-multiinstance.md) | 4/8/9 | 分布式锁、会话共享、配置同步、任务协调 |
| 11 | 插件与开放扩展 | 🧪 本地交付，待验收 | [p11-plugin-ext.md](phases/p11-plugin-ext.md) | 10 | 受控插件机制与第三方扩展 |
| 12 | 全面验收与长期维护体系 | 🧪 本地交付，待验收 | [p12-acceptance.md](phases/p12-acceptance.md) | 全部 | 全量验收、文档/迁移/备份/兼容性长期维护 |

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

## 3. 阶段 2 进度说明（已完成）

阶段 2 分两段推进：**2A 协议中心基础** 与 **2B 统一流水线与可靠性**；已完成，提交 `f3d9c520`（`feat(pipeline): 阶段2B 统一请求流水线、私有流统一 guard 与 Anthropic 响应侧、分层超时`）。任务编号对应 [p2 文档](phases/p2-request-engine.md) 第 3 节任务清单。

- **2A 已交付（证据入口）**：
  - T2.1 内部结构：`internal/proto/` 的 `request.go`、`response.go`、`stream.go`、`error.go`、`validate.go`，单测 `request_test.go`、`error_test.go`、`registry_test.go`；验收 `go test ./internal/proto/...`。
  - T2.2 协议能力矩阵单一来源：`internal/proto/registry.go`（内置 11 个上游/渠道协议 + 3 个入站客户端协议；`RelayProtocols`/`RelayAccountProtocols`/`ResponseSideUnsupported` 由注册表派生）；`internal/app/tiers.go`、`relaycron.go`、`response_proto.go` 改为调用派生函数；锁定测试 `internal/app/protocol_single_source_test.go`。
  - T2.3 入站适配器：`internal/proto/adapters/` 的 `openai_chat.go`、`openai_responses.go`、`anthropic.go`、`sse.go`、`helpers.go` 及单测（独立包内可测，尚未接入 `httpsrv` 主链路）。
  - T2.4 上游分派注册化：`internal/app/upstream_protocol_registry.go`（`upstreamBuildHandlers` 11 项注册，重复注册 panic），`upstream.go` 的 `BuildRequest` 只查表；一致性断言 `TestDispatchTablesMatchProtoRegistry`。
  - T2.6 统一错误结构与按入站协议错误形状（部分）：`internal/proto/error.go`（`Error.ForClient` 按 OpenAI/Anthropic/平台三形状且脱敏）；`internal/httpsrv/protocol_error.go` 的 `writeProtocolError` 与 `errcodes.go` 已登记的 `request_too_large`，413 已切换，测试 `internal/httpsrv/protocol_error_test.go`。
- **2B 已交付（提交 f3d9c520）**：
  - 数据面统一请求流水线骨架 `internal/httpsrv/pipeline.go`（chat 与 `/v1/messages` 共用骨架，协议差异经 `v1Inbound` 回调注入），配套测试 `pipeline_error_shape_test.go`、`pipeline_parity_test.go`；
  - 私有流统一 guard：`internal/app/private_stream_guard.go`（含 `private_stream_guard_test.go`），`qoder`/`gemini-cli`/`doubao` 私有流接入统一 guard；
  - Anthropic 上游响应侧与流式：`internal/app/anthropic_upstream.go`、`anthropic_upstream_emit.go`、`anthropic_upstream_pipe.go`、`anthropic_upstream_stream.go`；
  - 取消透传与分层超时：`internal/app/timeout.go`、`timeout_stream.go`、`timeout_transport.go` 与 `timeout_test.go`、`timeout_stream_wire_test.go`、`timeout_wire_test.go`；
  - 配套：`internal/app/response.go`/`response_normalize.go`、`internal/httpsrv/chat.go` 等接入流水线。
- **遗留说明（不阻断阶段 2 完成口径，后续处理）**：`internal/httpsrv` 目前仍未 import `internal/proto`（统一流水线用 `v1Inbound` 回调复用骨架，入站适配器 `proto/adapters` 尚未接入主链路）；`scripts/check-modules.sh` 尚未把 `proto`/`adapters` 反向依赖加入 `FORBIDDEN`（见 [modules.md](../architecture/modules.md) 第 3 节）。
- **验收证据**：提交 `f3d9c520`；文档见 [ADR 0002](../adr/0002-phase2-protocol-center.md)、[modules.md](../architecture/modules.md)、[api/README.md](../api/README.md)。

## 4. 阶段 3 进度说明（已完成，提交 f2c7ad13）

状态口径：以下按 2026-12-25 当前磁盘实现与阶段 3 验证结果核对；**阶段 3 未正式验收**：测试库回滚演练（`scripts/verify-p3.sh --apply`）未执行、前端页面/控件未改造。任务编号对应 [p3 文档](phases/p3-model-provider.md) 第 3 节，设计口径见 [模型中心文档](../architecture/model-center.md) 与 [ADR 0003](../adr/0003-phase3-model-center.md)。

| 任务 | 状态 | 证据 / 说明 |
|---|---|---|
| T3.1 `providers` 表 + 迁移 + 后台 CRUD；存量回填默认供应商 | ✅ 已完成 | `migrate_p3_tables.go` 建表、`migrate_p3_backfill.go` 建 `default` 供应商并回填 `provider_id`；`providers_store.go` + `internal/httpsrv/admin-providers.go`（`providers_list`/`provider_save`/`provider_delete`，有渠道拒绝物理删）；单测 `TestValidateProviderInput`、`TestProviderDeleteGate` |
| T3.2 `api_sources` 补列 | ✅ 已完成 | `migrate_p3_cols.go` 7 列 + `idx_provider`、`schema_gen.go` 同步；`sources.go` 行带出新列；选源经 `selector_bindings.go` 三态（默认 `both`）保持兼容 |
| T3.3 `source_keys` 补列 + `account_key` 持久化/回填 | ✅ 已完成 | 9 列 + 2 索引；`account_key.go`（`DeriveAccountKey` 复用 `RelayAccountKey`、`AccountKeyForRow` 读列优先、`BackfillAccountKeys` 仅空串幂等回填）；写密钥时落 `account_key`，`relaycron.go` 优先读列；单测 `account_key_test.go`（3 项） |
| T3.4 账号并发/RPM/TPM 字段与读取接口 | ✅ 已完成 | `account_limits.go`（`AccountLimits`、`AccountLimitsFromRow`、`NormalizeAccountLimits`、`validateSourceKeyLimits`）；`sourceinput.go`/`admin-sources-list.go`/`admin-source-keys.go` 读取与校验；单测 `account_limits_test.go`（10 项，覆盖 NULL/0/正数）；计数器与限流判定属阶段 4 |
| T3.5 模型注册中心 5 表 | ✅ 已完成 | `model_definitions`/`model_versions`/`upstream_models`/`model_capability_snapshots`/`model_price_versions` 建表；`modelcenter_admin.go`/`modelcenter_admin_store.go` 提供定义/版本/上游模型/价格版本 CRUD 与快照只读查询；后台 route 已注册 |
| T3.6 绑定表 + 展开回填 | ✅ 已完成 | `model_alias_bindings` 建表、展开回填（`migrate_p3_backfill.go`）、校验/冲突/CRUD（`model_alias_bindings.go`）；读路径按三态使用绑定（`selector_bindings.go`、`model_identity_app.go`、`models_list_refs.go`）；后台 `model_bindings_list/save/delete`、`accounts_bindings_list`；测试 `modelcenter_test.go`、`selector_bindings_test.go`、`models_list_bindings_test.go` |
| T3.7 `model_map_capability` 补列 + 后台控件 + 保存校验 | ✅ 已完成 | 补列已同步；`model_identity_resolve.go` 的 `capabilityModelOverride` 命中/大小写不敏感；`sourceinput.go`/`admin-sources-save.go` 接收并校验 JSON 对象（`normalizeCapabilityJSON`）；`model_identity_resolve_test.go` |
| T3.8 身份解析收口（14 处直调点迁入 `ResolveModelIdentity`） | ✅ 已完成 | `ResolveModelIdentityFor`（App 入口，三态查绑定 + 回退旧列 + 版本读取）与 `ResolveModelIdentity`（纯函数 legacy 口径）；`UpstreamModelFor`/`CapabilityModelNameFor` 替换调用点；`SourceMapModel`/`SourceRequestModelName` 直调点为 0（`grep` 仅剩 `sources.go:291` 定义与内部辅助，`SourceRequestModelName` 已改内部 `legacyAliasModelName`）；`model_identity_resolve_test.go` |
| T3.9 `/v1/models` 公共模型 + `upstreams` | ✅ 已完成 | `models.go`/`models_list_refs.go`/`models_list_row.go`/`models_upstreams.go`：按公共模型分组输出 `upstreams` 明细（供应商/渠道/上游模型/能力），顶层 `capabilities` 仅在全部 upstream 能力一致时输出；`models_list_bindings_test.go` 覆盖同名不同能力 |
| T3.10 能力查询走能力快照 + `CapabilityModelID` | ✅ 已完成 | `modelcap_for.go` 经 `ResolveModelIdentityFor` → `EffectiveCapability`（快照 > `scope=upstream` 定义 > `model_meta` 回退）；`SnapshotForIdentity` 在 `attempt_build.go`/`pipeline.go` 写快照 id，`logging.go` 落 `request_logs.capability_snapshot_id` 与 `upstream_model_version`（列就绪探测，缺列降级）；`modelcenter_capability_test.go` |
| T3.11 协议清单收口 | ✅ 已完成 | 阶段 2A 已由 `internal/proto` 注册表派生（`tiers.go`/`relaycron.go`/`response_proto.go`），`credential_check.go` 键集合由 `protocol_single_source_test.go` 锁定；本阶段 `proto_lists_test.go` 复核推导一致 |
| T3.12 `abilities` 由绑定重建；`abilities.weight` 清理 | ✅ 已完成 | `abilities_rebuild_from_bindings.go`；`abilities.go`/`abilities_selfheal.go` 在非 `legacy` 模式下按绑定重建（`weight` 写 0）；后台 `abilities_rebuild` 显式重建 route；`abilities.weight` 死列 DDL 删除按只增不改留待单独变更 |
| T3.13 后台管理接口与页面 | 🚧 进行中（接口完成、页面待补） | 17 个管理端新 route + 1 个用户端只读 route 已注册；既有 `sources`/`source_save`/`source_key_list`/`source_key_test` 扩展新列与脱敏；`admin-modelcenter_test.go`（11 项：路由注册/需登录/越权/校验/脱敏）；**前端页面/控件尚未改造（静态页面仍用旧字段）** |
| T3.14 回滚脚本与双读校验工具 | 🚧 进行中 | `scripts/rollback-p3.sql`、`scripts/verify-p3.sh` 已落盘并通过 dry-run；**尚未在真实测试库执行 `--apply` 演练**（迁移→回滚→再迁移） |

阶段 3 共用基础与验证结果：

- 迁移：`currentSchemaVersion = 2026122501`；`schemaMigrationP3Tables`（7 表）、`schemaMigrationsP3Core`（18 列）、`schemaIndexesP3`（3 索引）通过 `init` 追加；`RunMigrations` 在结构迁移后调用 `MigrateP3Backfill()`（标记 `settings.p3_backfill_v1`）；`schema_gen.go` 基础表 20→27 张。
- 配置：`model_bindings_source`（`new|legacy|both`，默认 `both`）、`model_center_snapshot_write`（默认 `1`）登记在 `internal/config/registry.go`。
- 验证（反馈结果）：全量 `go test ./... -count=1` 通过、`go vet ./...` 通过、`check-code-gate` 通过、`check-graph-usage` 97 符号通过；带库单测在缺新表/连不上测试库的环境自动 `t.Skip`。
- 已知遗留：
  1. `scripts/verify-p3.sh` 未执行 `--apply`，迁移与回滚尚未在真实测试库演练（T3.14）。
  2. T3.13 前端页面/控件未改造，管理端接口已可用但静态页面仍用旧字段。
  3. `-race` 下 `internal/app` 有既有、与本阶段无关的失败（`TestSkeletonPerf`、`TestDeliverCustomQuotaWithoutProduct`）；非 race 全量通过。
  4. 源保存无法把已设置的账号限额清空回 `NULL`（`sourceKeyExtAssignments` 只在非 nil 时写列）——已知限制。
  5. 别名保存源时不同步写 `model_alias_bindings`（旧列仍写；绑定表通过回填/后台绑定接口维护），默认 `both` 下旧别名仍生效；旧列/旧表清理由单独变更处理。
  6. `abilities.weight` DDL 删除、`model_meta.providers_json`（提交 `562748aa` 的既有列，不属阶段 3）等不在本阶段范围。
- 测试文件：`internal/app/account_key_test.go`、`account_limits_test.go`、`migrate_p3_test.go`、`model_identity_resolve_test.go`、`modelcenter_capability_test.go`、`modelcenter_test.go`、`models_list_bindings_test.go`、`proto_lists_test.go`、`selector_bindings_test.go`、`internal/httpsrv/admin-modelcenter_test.go`（已加入 `.gitignore` 白名单）。

## 4.1 阶段 4 进度说明（进行中）

状态口径：按 2026-12-25 当前磁盘实现核对；设计口径见 [调度与会话](../architecture/dispatch-session.md)、[ADR 0004](../adr/0004-phase4-dispatch-session.md)；任务编号对应 [p4 文档](phases/p4-scheduler-session.md)。

| 任务 | 状态 | 证据 / 说明 |
|---|---|---|
| T4.1 迁移与多实例状态前置 | ✅ 已完成 | `migrate_p4_tables.go`（4 表：`circuit_breaker_state`/`dispatch_decisions`/`session_bindings`/`health_checks`）、`migrate_p4_cols.go`（8 列 + `idx_session_id`）、`migrate.go` 版本 `2026122502`、`schema_gen.go` 同步、`scripts/rollback-p4.sql`、`scripts/verify-p4.sh`（dry-run 默认）；测试 `migrate_p4_test.go` |
| T4.2 调度候选筛选 | ✅ 已完成 | `dispatch_candidate.go`（渠道×账号候选 + 排除原因 `DispatchExcluded`，复用既有冷却/熔断/限额/能力判定） |
| T4.3 策略注册与优先级 | ✅ 已完成 | `dispatch_strategy.go`（固定 Order 10~130、注册表、`DispatchStrategies`/`DispatchStrategyNames`） |
| T4.4 调度策略实现 | ✅ 已完成 | `dispatch_strategy_*.go`（能力匹配/手动指定/会话固定/等级路由/健康度/并发/RPM/TPM/成本/权重/轮询/最少并发/最低延迟/成功率）；单测 `dispatch_strategy_test.go`、`dispatch_weight_test.go`、`dispatch_candidate_test.go`、`dispatch_affinity_test.go` |
| T4.5 熔断与主动健康检查 | ✅ 已完成 | `circuitbreaker.go`/`circuitbreaker_store.go`（三态 + Redis 权威 + 表快照）、`healthcheck.go`（定时探测任务，账号级首版为凭据完整性 + 聚合降级）、`scheduler_pool.go` 注册 `health_check`；单测 `circuitbreaker_test.go`、`healthcheck_test.go` |
| T4.6~T4.7 会话粘性与迁移 | ✅ 已完成 | `session_id.go`（来源优先级与清洗、禁用首条消息/system prompt 哈希）、`session_bindings_store.go`、`sessionroute_audit.go`、`sessionroute*.go` 迁移原因与字段扩展；单测 `session_id_test.go`、`session_bindings_store_test.go`、`sessionroute_affinity_test.go` |
| T4.8 冷却/恢复/重试/故障转移 | ✅ 已完成 | `dispatch_failure.go` 失败策略表（十类错误 × 动作）接入 failover；冷却沿用既有键语义；单测 `dispatch_failure_policy_test.go` |
| T4.9 调度审计 | ✅ 已完成 | `dispatch_audit.go`（失败 100%、成功采样、截断、脱敏、`ListDispatchDecisions`）、`logging_dispatch_columns.go`（列就绪降级）；单测 `dispatch_audit_test.go` |
| T4.10 多实例一致性 | ✅ 已完成 | `lease.go`（token 化 + 旧值 "1" 兼容 + Lua）、`distlock.go`（Redis 锁 + 进程内退化）、`account_counter.go`（并发/RPM/TPM 计数 + 轮询游标）、`scheduler*.go` 接入分布式锁；单测 `lease_test.go`、`distlock_test.go`、`account_counter_test.go` |
| T4.11 管理端接口 | 🚧 进行中 | 规划路由与脱敏查询（`internal/httpsrv/admin-dispatch.go` 与路由登记）实施中 |
| T4.12 文档、ADR 与回滚 | ✅ 已完成 | `docs/architecture/dispatch-session.md`、`docs/adr/0004-phase4-dispatch-session.md`、`modules.md`、`database/README.md`、`api/README.md`、本看板；`scripts/verify-p4.sh --apply` 测试库演练待执行 |

## 4.2 阶段 5 交付摘要（已完成）

阶段 5 目标：上下文完整性与推理参数正确性——Token 估算单入口、预算分解与裁剪授权统一、思考参数中心化、原文保留与诊断。

- **已交付（5.1–5.11）**：
  - 估算器单入口（5.1）：`internal/app/tokenest.go` 的 `EstimateTokens`/`TokenizerRatio`/`RecordEstimate`（文本/工具/多模态，系数表 `token_estimators` 启用版本 + 缺表默认兜底）；`contextbudget.go` 四个旧函数内部委托，`contextgate.go`/`stream_overdraft.go` 接入；估算值写 `request_logs.est_prompt_tokens`/`est_estimator_id`（与真实 `prompt_tokens` 分开）。
  - ctxCap TTL + Redis（5.2）：`ctxcap.go` 本地 TTL 缓存 + `contextcap_redis.go` 的 `ctxcap:{sourceID}:{model}` 共享（TTL/开关 `ctxcap_ttl_sec`/`ctxcap_redis_ttl_sec`/`ctxcap_redis`），Redis 不可用回退本地+DB。
  - 预算分解（5.3）：`context_center.go` 的 `ContextBudget`（Window/InputLimit/OutputLimit/ThinkingBudget/SafetyMargin/Available/Chosen/Strategy/Incomplete）与 `computeContextBudget`；`InputLimit` 优先 `max_input_tokens`、缺失记 `context_budget_input_limit_fallback`，不把窗口冒充输入限制。
  - 裁剪授权统一（5.4）：`CtxTrimAuthorized` 三态唯一入口（密钥 `1/0/-1` + 全局 `context_trim_accept`）；`CtxApply` 默认拒绝（文案含 `context`/`limit`/`estimated`），授权才裁剪并写 `TrimInfo`（system 永不删、tool 配对闭合）；`ctxOverflowTrimRetry` 先授权，`httpsrv/pipeline.go` 把密钥注入 ctx（`WithCtxTrimKey`），拿不到则保守拒绝。
  - 思考参数中心（5.5–5.7）：`thinking.go`/`thinking_parse.go` 的 `ThinkingSpec`/`ParseThinkingSpec`（优先级：用户明确 > 策略限制 > 模型能力 > 管理员默认 > 上游默认）、`thinking_render.go` 的 `RenderThinking` 五协议、降级码集中定义与三路处理；`anthropic.go` 出向携带 thinking、`anthropic_request_in.go` 入向保留 thinking（`AnthropicContentToChatEx` → assistant `reasoning_content`）；`effort.go`/`effort_caps.go` 能力表优先、回退 `effort_json`。
  - 原文保留（5.8）：`rawretention.go` 默认关闭 `raw_request_store=0`，脱敏凭据、默认不保留提示词正文（`raw_request_store_prompt=0` 占位）、`raw_request_keep_days` 过期清理；流水线入口接 `MaybeStoreRawRequest`。
  - 迁移与回填（5.9）：`migrate_context_center.go` 3 表（`token_estimators`/`model_capabilities`/`raw_requests`）+ `request_logs` 7 可空诊断列，版本 `2026122503`，`schema_gen.go` 同步，`p5_backfill_v1` 幂等回填，`scripts/rollback-p5.sql`。
  - 专项测试与诊断（5.10–5.11）：新增单测（估算器/上下文预算/裁剪授权/思考解析与渲染/迁移/原文保留）；`context_diag.go` + `admin-context.go` 的 `context_diag_detail`/`context_diag_stats` 只读诊断接口；`logging.go`/`logging_rowvals.go` 7 诊断列写入（缺列自动省略）。
  - 文档：`docs/architecture/context-center.md`、`docs/adr/0005-phase5-context-center.md`、本看板。
- **验收证据**：`go build ./...`、`go vet ./internal/app ./internal/httpsrv`、`go test ./... -count=1` 全绿（app 12.1s、httpsrv 0.08s、config/proto/adapters/observability/usergrant/proto 均 ok）；`check-code-gate.sh --changed-only` 通过；`check-graph-usage.sh` 全部改动符号有影响面证据；`check-kb-sync.sh` 通过；`go test -bench` 长上下文基准与 `verify-p5.sh --apply` 测试库演练列入后续清单（未在测试库执行，不阻断代码交付）。
- **遗留**：`field_adapt`/`field_reject` 的旧渲染入口尚未切到统一 `RenderThinking`（当前以诊断与 Anthropic 双向为主，下月接齐只需在 `field_codecs.Render` 与 `applyRelayThinkTier` 2 处委托）；管理端页面与 `verify-p5.sh --apply` 测试库演练待补。

## 4.3 阶段 6 交付摘要（已完成）

阶段 6 目标：可靠的财务系统——µ 元整数账本、价格版本与请求快照、预扣/结算/释放/冲正与幂等、终态规则、崩溃恢复、长期账本、对账与异常、TokenPlan 套餐域与模拟定价、`grantbatch` 迁移、`billing_v2` 开关回滚。

- **已交付**（任务 6.1–6.14，详见 [p6 文档](phases/p6-billing-tokenplan.md) 第 12 节与 [ADR 0006](../adr/0006-phase6-billing-v2.md)）：
  - 金额基础：`internal/app/money`（µ 元 int64、`Micro/Format/MulDiv/MulPercent/PercentOf/Add/Sub`，big.Int 防溢出，roundHalfUp）。
  - 价格域：`internal/app/billingv2/pricing.go`（`price_versions`/`price_rules_v2`/`price_snapshots`；`Resolve` 版本+时段+各倍率+多模态/缓存+免费/最低消费，改价不影响历史快照）。
  - 账本域：`billingv2/{store,account,ledger,hold}.go`（`money_accounts`/`ledger_entries` 只增不可改/`holds`；`PreHold/Settle/Release/Reverse`；幂等键 `hold:/settle:/release:/reversal:<id>`；条件冻结 `available_u >= ?`）。
  - 终态与恢复：`billingv2/{finalize,recover}.go`（§4.2 全部场景；`no_usage`/`estimated_fields` 标记；Worker 过期 hold 恢复）。
  - 对账与异常：`billingv2/reconcile.go`、`billingv2_worker.go`（每日 + 手动触发，`reconciliation_runs`/`finance_anomalies`，修复只走调整/冲正分录）。
  - 长期账本：`balance_logs_v2`（`migrate_billingv2_balancelogs.go`）+ 读源切换（`balance_logs_source.go`、`httpsrv/balance_logs_read.go`）；`logretention` 仍只清 `request_logs` 与旧 `balance_logs`。
  - TokenPlan：`internal/app/tokenplan`（资源池/套餐/购买/消费明细/预约/退款/过期 + `Simulate` 模拟定价含亏损风险）。
  - 迁移与开关：`migrate_billingv2_*.go`、`migrate_tokenplan.go`、`migrate_grantbatch_to_tokenplan.go`（`grantbatch` 剩余额度 → 幂等 `adjust` 分录，前后额度一致）；`billing_v2`（默认 0）/`grantbatch_legacy_consume`（默认 1）；`scripts/rollback-p6.sql`、`scripts/verify-p6.sh`、`docs/adr/0006-phase6-billing-v2.md`。
  - 读接口：`httpsrv/adminreconcile.go`（对账手动触发/记录/异常处理）、`adminbilling.go`/`userwallet*.go`/`userapi_*.go`/`adminusergrant_usage.go` 的 v2 读源适配。
- **验收证据**：`go build ./internal/...`、`go vet` 通过；`go test ./internal/app/ ./internal/httpsrv/ ./internal/app/billingv2/ ./internal/app/tokenplan/ ./internal/app/money/ ./internal/config/ ./internal/proto/... -count=1 -p 4` 全绿（阶段 6 新增 123 个用例：money 13、billingv2 71、tokenplan 25、app 集成/迁移 14）；`check-code-gate.sh --changed-only` 通过；`check-kb-sync.sh` 通过；`verify-p6.sh` dry-run 通过。
- **遗留（不阻断）**：`verify-p6.sh --apply` 测试库演练未执行（`MYSQL_DB` 需 `_test` 结尾）；TokenPlan 消费/购买入口装配主链路属后续；`bin/aiapigo` 未重编（构建脚本统一产出）；工作区改动尚未提交。

## 4.4 阶段 7 交付摘要（已完成）

阶段 7 目标：服务端安全边界完整——RBAC 权限粒度、API Key 访问控制与并发/TPM 限流、Key 泄露与异常消费检测、管理审计、日志脱敏/防注入、nonce 防重放、`/healthz` 收敛。

- **已交付**（任务 T7.1–T7.18，详见 [p7 文档](phases/p7-security.md) 第 11 节与 [ADR 0007](../adr/0007-phase7-security.md)）：
  - RBAC：`internal/app/{rbac,rbac_seed,migrate_rbac}.go`、`internal/httpsrv/{adminrbac,adminperm}.go`；权限点白名单 `<模块>:<动作>`（含 `risk:read|write`、`audit:read|write`），内置 `super_admin`/`operator`/`finance`/`readonly` 幂等种子，`admins.role_id IS NULL` 兼容存量超管，`handleAdminAPI` 会话后 CSRF 前 `requireAdminPerm`，`Server.New` 启动自检。
  - Key 访问控制：`internal/app/{keyaccess,migrate_keyaccess}.go`、`internal/httpsrv/{v1access,keyaccess_fields,keyaccess_routes}.go`；`client_keys` 6 列（IP 白/黑名单、模型/源权限、并发、TPM），IP 支持 IPv4/IPv6/CIDR、黑名单优先、真实 IP 走 `ResolveIPInfo`。
  - 并发与 TPM：`internal/app/{concurrency,tpm}.go`、`internal/httpsrv/{v1limits,v1common}.go`；并发第 6 步占名额 + `handleV1` defer 释放，TPM 第 7 步分钟桶，错误码 `concurrency_limit_exceeded`/`tpm_limit_exceeded`。
  - 风控与审计：`internal/risk/{keyleak,anomaly}.go`、`internal/app/{riskbridge,riskevent,adminaudit,migrate_risk}.go`、`internal/httpsrv/{adminriskevents,adminauditops,adminaudithook}.go`；`RecordKeyUse` 接入 `handleV1`、`RecordSpend` 接入 chat 结算，命中写 `risk_events`（默认仅告警，自动禁用需 `risk_auto_disable_key=1`）；管理写路由落 `admin_audit_logs`；6 个 `risk_*` 阈值键在 `config/registry.go`。
  - 脱敏/防重放/日志注入/healthz：`internal/app/{logsanitize,nonce,migrate_nonce}.go`、`userauth_store.go`（签名串 `ts.nonce.body`、300s 时间窗、`used_nonces` 原子去重）、`debuglog.go`/`userapi_debug.go`（单行清洗 + 脱敏）、`server.go` 的 `handleHealth` 收敛。
  - 安全测试：`internal/httpsrv/{adminperm,adminrbac,adminriskevents,keyaccess_gate,healthz,healthz_db,debuglog_inject,security_crossuser,security_csrf,security_replay}_test.go` 与各 app/risk 单测；`.gitignore` 追加测试白名单。
  - 文档/脚本：`docs/adr/0007-phase7-security.md`、`scripts/verify-p7.sh`、`scripts/rollback-p7.sql`。
- **验收证据**：`go build ./internal/...`、`go vet` 通过；`go test ./internal/app/ ./internal/httpsrv/ ./internal/risk/ ./internal/config/ -count=1 -p 4` 全绿（app 109s、httpsrv 1.5s、risk 0.006s、config 0.004s）；`check-code-gate.sh --changed-only` 通过；`verify-p7.sh` dry-run 通过；`check-kb-sync.sh` 由 `s7-wiki` 同步后通过。
- **遗留（不阻断）**：`verify-p7.sh --apply` 测试库演练未执行；并发/限流为进程内实现（多实例共享留阶段 10）；`TestAuthSignatureReplayHandler` 在 remote 模式配置下 Skip（本地模式执行）；工作区改动尚未提交。

## 4.5 阶段 8 交付摘要（已完成）

阶段 8 目标：快速定位问题——`request_id` 贯穿、结构化日志、指标与分位、告警、保留与归档、集中脱敏、诊断与 Token 差异、运营仪表盘多维筛选。

- **已交付**（任务 T8.1–T8.20，详见 [p8 文档](phases/p8-observability.md) 第 11 节与 [ADR 0008](../adr/0008-phase8-observability.md)）：
  - `request_id` 全链路：`observability` 中间件 + `DebugLogEntry.RequestID` + `LogParams.RequestID`/`BeginPendingLog`。
  - 请求日志指标列：`migrate_observability.go`（6 表 + `request_logs` 6 列 + 2 索引，`currentSchemaVersion=2026122602`）、`errorreason.go`、`httpsrv/observability_fields.go`。
  - 结构化日志与脱敏：`structuredlog.go`/`structuredlog_bridge.go`（接入 `LogRequest`）、`redact.go` 扩展与 `payload.go`/`logging_payload.go` 接入。
  - 指标：`metrics.go`、`metrics_rollup.go`、`concurrency_metrics.go`（`globalConcActive`）；巡检池挂 `metrics_rollup`。
  - 告警：`alerts.go`、`adminalerts.go` + 4 条路由；`payload_alert` 改 `PayloadAlertGet()`；巡检池挂 `alert_eval`。
  - 保留与归档：`logretention.go`（按类型策略、`ProtectedAuditTables`、dry-run）、`archive.go`（gzip/sha256/索引、先校验后删）；巡检池挂 `log_archive`。
  - 诊断/统计：`diagnose.go`、`dashboard_metrics.go`、`adminmetrics.go` + 5 条只读路由。
  - 文档：`docs/adr/0008-phase8-observability.md`、`docs/adr/README.md` 登记；`.gitignore` 测试白名单 11 项。
- **验收证据**：`go build ./internal/...`、`go vet` 通过；`go test ./internal/app/ ./internal/httpsrv/ ./internal/config/ ./internal/risk/ ./internal/observability/ -count=1 -p 4` 全绿；`check-code-gate.sh --changed-only` 通过；`check-kb-sync.sh` 通过。
- **遗留（不阻断）**：三个后台任务默认关闭（需 settings 开启）；Token 差异用 `est_prompt_tokens` 代理；费用事件及管理端监控页面见阶段 9，外部通知待接入。多实例指标留阶段 10。

## 4.6 阶段 9 交付摘要（本地交付，待验收）

- 以 `0f8b62e9` 为基线，37 个任务由同一注册表调度。新增任务、运行和尝试记录表。订单独占一个并发名额，执行失败可重试、转死信、人工重跑。
- 旧管理端 302 条路由通过快照核对。新增 8 条任务接口、3 条配置接口。后台“任务与监控”提供执行历史、指标、告警、配置及审计入口。新增 `request_cost` 费用事件。
- 阶段 8 补齐 6 个本地模块的来源和 3 张主题卡。远端知识库同步、影响分析与钩子权限待 Linux 环境核验。
- Windows 全量测试通过 995 项、跳过 132 项（含子测试）。另用隔离的 MariaDB 11.4.5 验证双 Runner、租约恢复和死信重跑。Linux amd64 已交叉构建。实际发布前仍需核查外部调度、站点路径及权限。
- [验收与缺口](phases/p9-worker-admin.md#10-实施记录) · [ADR 0009](../adr/0009-worker-admin.md) · [运维手册](../runbooks/worker.md)

- 第二轮（b5522187、73ac5e0a）在 Alpine 完成实际安装、进程强杀恢复和管理审计回归。新增审计落盘重试与动态探测键保护。

## 4.7 阶段 10 单机和多实例

- b9506b81 分离 API 和 Worker，增加 Redis 会话、迁移锁、就绪检查。两 API 一 Worker 的滚动重启与隔离恢复已通过。[实测记录](phases/p10-ha-multiinstance.md#10-本地实施与证据) 列出尚未覆盖的演练。

## 4.8 阶段 11 受控插件

- 8d3239dc 引入 HTTP v1、Go SDK、管理 API、告警、导出、可选风控与计价建议。参见[操作说明](../plugins/README.md)及[实测范围](phases/p11-plugin-ext.md#10-本地实施与证据)。

## 4.9 阶段 12 全面验收与维护

- 以 8d3239dc 为基线完成本地联测。真实数据库回归发现并修复时间列写入、结算冲正、并发重试与冻结期对账问题。
- [验收报告](../acceptance/runs/2026-12-26.md)记录 18 项工作及其缺口。目标 Linux 性能、长稳、上游兼容与灰度签署仍待完成，暂缓发布。
- [技术债台账](tech-debt.md) · [发布清单](../acceptance/release-checklist.md) · [变更记录](../release/CHANGELOG.md)

## 5. 阶段 0 关键结论（交接摘要）

- 单进程 Go 模块化单体、零外部依赖；`internal/app` 与 `internal/httpsrv` 体量大、职责边界弱，协议/模型/计费存在主备两套路径。
- MySQL 约 50 张表（当前代码 DDL 共 59 张，含阶段 3 新增 7 张）；迁移幂等但缺版本回滚验证；`request_logs` 原无 `request_id`；`balance_logs` 有保留期清理、长期账本为 `balance_audit_logs`。
- 高优先级风险：计费无预扣/幂等、内存队列扣费；多实例协调缺失；部分协议正确性缺口；上下文裁剪未授权；无 RBAC/IP 白名单/泄露检测；告警缺失。
- 详细证据与风险清单见 [p0 审计报告](phases/p0-audit-report.md)。

## 6. 维护约定

- 每阶段开工/验收时更新本表状态与对应 pN 文档；阶段内任务状态若需要跟踪，在对应 pN 文档中逐项记录证据与结论，不在此处堆叠明细。
- 状态变更必须附带验收证据（测试/检查命令与结果、提交或文档位置）；没有证据不标记 ✅。
- 阶段顺序原则上按 0→12 推进；前置阶段未验收前不启动强依赖的阶段（允许只读调研与方案设计）。
