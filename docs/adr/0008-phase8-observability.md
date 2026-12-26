# ADR 0008: 阶段 8 可观测性与监控日志关键决策

- 状态：已接受
- 日期：2026-12-26
- 关联：[p8 文档](../plan/phases/p8-observability.md)、[进度看板](../plan/progress.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)

## 背景

阶段 0 审计确认：日志无统一 `request_id` 串联、请求指标字段缺失、无延迟分位/并发/吞吐指标、无告警（`payload_alert` 恒 `nil`）、日志保留仅单一天数、`request_body`/上游错误/结构化日志缺少集中脱敏、仪表盘缺多维筛选。

阶段 8 目标：出现问题时能快速定位——`request_id` 全链路贯穿、结构化日志、指标聚合与 P95/P99、告警规则、日志保留与归档、集中脱敏、错误诊断与 Token 差异、运营仪表盘多维筛选。

## 决策

1. **`request_id` 全链路（`internal/observability` 已有中间件 + `internal/httpsrv/observability_fields.go`）**：入口 `RequestIDMiddleware` 复用合法 `X-Request-Id`（`[A-Za-z0-9._-]{8,64}`）否则生成 32 位 hex，写 ctx 与响应头；`DebugLogEntry` 增 `RequestID` 并由各采集点带入；`LogParams.RequestID` 落 `request_logs.request_id`；`BeginPendingLog` 同写。
2. **请求日志指标列补齐（`migrate_observability.go`）**：`request_logs` 新增 `protocol`/`upstream_model`/`upstream_status`/`retry_count`/`error_reason`/`concurrency_at_start` 6 列 + `idx_model_time`、`idx_source_time` 2 索引；`LogRequest` 按列存在性写入（发版窗口缺列不报错）；`currentSchemaVersion` 升 `2026122602`。
3. **错误原因归一化（`errorreason.go`）**：`NormalizeErrorReason(errMsg, httpStatus, errorSource)` 归到 `upstream_timeout`/`upstream_rate_limit`/`upstream_auth`/`upstream_model_not_found`/`upstream_error`/`client_cancel`/`local_block`/`no_source`/`empty`；`LogRequest` 在 `ErrorReason` 为空时自动归一化。
4. **结构化日志（`structuredlog.go` + `structuredlog_bridge.go`）**：一行 JSON（`time/level/component/request_id/user_id/role/model/source_id/event/fields`），写 `<RuntimeDir>/logs/app-YYYY-MM-DD.log`，按站点时区切日，级别过滤读 `structured_log_level`（默认 info），单文件上限读 `log_max_bytes`（0 不限）；敏感键复用 `isRedactJSONKey` 整值替换 `[REDACTED]`，字符串统一 `SanitizeLogText` 截断保证单行不注入；`LogRequest` 末尾调 `LogRequestStructured`，一处覆盖全部调用方。
5. **集中脱敏（`redact.go` + `payload.go`/`logging_payload.go` 接入）**：新增 `RedactJSONForLog`（敏感键整值替换、`messages` 只留长度+sha256 前 12 位摘要）、`RedactUpstreamError`（复用 `RedactText` + 截断）与 `redactPayloadPtrs` 在载荷落盘/入库前做统一脱敏；复用阶段 7 的 `SanitizeLogText`/`RedactKey`/`RedactAuthorization`/`RedactHeaders`/`RedactMap`，不重复实现。
6. **指标聚合与分位（`metrics.go` + `metrics_rollup.go` + `concurrency_metrics.go`）**：固定延迟桶 10/50/100/250/500/1s/2s/5s/10s/30s/60s/+Inf，直方图 JSON 编解码与 `Percentile`（P95/P99，空直方图 0）；ttft 只计 `>0`（非流式 `-1` 不参与）；`rollupMetricsMinute` 重算最近 5 个完整分钟并 `ON DUPLICATE KEY UPDATE` 覆盖写（幂等），`rollupMetricsHourly/Daily` 从分钟汇总；并发采样每 10s 写空维度汇总行的 `max_concurrency`/`avg_concurrency`（与分钟重算互不覆盖）；`globalConcActive` 全局原子计数在 `AcquireKey`/release 中增减。全部受 `metrics_rollup_enabled`（默认 0）控制，巡检池任务 `metrics_rollup` 挂载。
7. **告警系统（`alerts.go` + `adminalerts.go`）**：`alert_rules`/`alerts` 两表；`EvalOperator`（gt/gte/lt/lte）、`AlertFingerprint`（规则+维度 sha256 前 16 hex）、进程内 `for_sec` 计时器、`cooldown_sec` 冷却、同指纹 active 更新值不重复插入、不满足则 `resolved`；metric 白名单含 `error_rate/p95_ms/avg_ms/ttft_ms/total_requests/provider_fail_rate/payload_degraded`；`payload_degraded` 读 `PayloadAlertGet()`；`EvaluateAlerts` 受 `alert_eval_enabled`（默认 0）控制、巡检池任务 `alert_eval` 挂载。管理端路由 `alerts_list`/`alert_ack`/`alert_rules_get`/`alert_rules_set`（RBAC `risk:read`/`risk:write`）；`adminsdashroute.go`/`adminlogs.go` 的 `payload_alert: nil` 改为 `PayloadAlertGet()`。
8. **日志保留与归档（`logretention.go` + `archive.go`）**：`log_retention_days`（JSON 按 `request_logs`/`payload`/`debug_log`/`structured_log`）解析失败回退默认、天数钳制 `minRetainDays..maxRetainDays`；`ProtectedAuditTables()` 白名单（`balance_audit_logs`/`admin_audit_logs`/`risk_events`/`balance_logs_v2`/`ledger_entries`）永不清理；`PurgeExpiredLogsDryRun` 只统计不删；归档到 `<RuntimeDir>/<log_archive_dir 默认 archive>/`，request_logs 每批 2000 行导出 gzip JSONL + `.sha256` 旁路 + `log_archive_index` 索引，**文件写入并校验成功后才 DELETE 对应行**；`VerifyArchiveFile` 校验 sha256 与 gzip 可读；`maybeArchiveLogs` 受 `log_archive_enabled`（默认 0）控制、巡检池任务 `log_archive`（heavy）。
9. **诊断与统计（`diagnose.go` + `adminmetrics.go` + `dashboard_metrics.go`）**：`ErrorClassBucket`、`ComputeTokenDiff`（缺失 usage/负值不误报、分母 0 判 100%）、`DiagnoseFilter` 统一筛选与钳制（Hours 1..720 默认 24、Limit 1..200 默认 50）；`DiagnoseErrors`/`TokenDiffReport`（代理口径：平台实际 prompt_tokens vs 估算 est_prompt_tokens，只读不改计费）/`ProviderAccountStats`/`UsageCostStats`/`DashboardMetrics`（总览+按模型/源/账号/协议 + P95 由指标直方图估算）。管理端只读路由 `diagnose_errors`/`token_diff`/`provider_stats`/`usage_stats`/`dashboard_metrics`，RBAC `audit:read`。
10. **统一路由元数据**：沿用阶段 7 已有 `adminRoute{h, ro, pub, perm}` + `permCode` + `assertAdminPerms` 启动自检（新增路由均显式标 `perm` 与 `ro`），不另起一套注册表，避免双表漂移。

## 后果

- 正向：请求异常可从 `request_id` 串起 `request_logs`/`debug.log`/结构化日志/审计/告警；指标与分位可查询；告警可配置、可触发、可确认、可恢复；`payload_alert` 不再恒 `nil`；过期日志归档可校验；载荷与结构化日志统一脱敏。
- 代价/风险：`metrics_rollup`/`alert_eval`/`log_archive` 默认关闭，需在 settings 开启；`request_logs` 大表加列/加索引需低峰执行并评估 MDL 锁；Token 差异当前用估算值作代理指标，待上游原始 usage 落库后替换数据源；结构化日志缺 `cost` 字段（`cost` 由 `logging_cost.go` 单独回写，记遗留）。
- 后续：外部监控接入（Prometheus 等）与多实例指标聚合留阶段 10；告警邮件/Webhook 通知留阶段 9；管理端告警/仪表盘前端页面按需补。

## 备选方案

- 指标直接用 Redis 计数：持久化弱且阶段 10 才有多实例方案，未采用；MySQL 落 `metrics_*` 表 + 内存采样。
- 归档先删行再写文件：有丢数据风险，未采用；写文件→校验→写索引→删行。
- 另建一套统一路由注册表：与阶段 7 的 `adminRoute/perm` 双表易漂移，未采用。
- Token 差异新增上游 usage 列：本轮不改表结构，先用 `est_prompt_tokens` 作代理并在结果注明口径。

## 兼容性与回滚

- 新表 `IF NOT EXISTS`、新列查列后 `ADD COLUMN`，均幂等；旧数据列默认值空/0。
- 三个后台任务（`metrics_rollup`/`alert_eval`/`log_archive`）均由 settings 开关单独控制，默认 0；关闭后退回按需查询模式，不影响在线请求。
- 新增管理端只读/告警路由沿用阶段 7 RBAC 与审计；旧路由与现有统计字段行为不变（只增字段）。
- 验证：`go build ./internal/...`、`go test ./internal/app/ ./internal/httpsrv/ ./internal/config/ ./internal/risk/ ./internal/observability/ -count=1 -p 4` 全绿；`check-code-gate.sh --changed-only` 通过；`check-kb-sync.sh` 同步后通过。
