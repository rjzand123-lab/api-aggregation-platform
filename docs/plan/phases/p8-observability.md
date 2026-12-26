# 阶段 8：监控、日志与诊断系统 — 详细实施文档

> 依据：《docs/plan/aiapigo-implementation-plan.md》阶段 8（L1955-1979）、3.11 监控与可观测中心（L960-1006）、3.12 日志与诊断中心（L1006-1041）、第十一章测试（L2229-2332）、第十五章禁止事项（L2467-2498）；阶段 0 审计结论（直接采用）。
> 项目根：/www/wwwroot/api.yiqion.cn。

## 1. 目标与范围

### 1.1 目标
出现问题时能够快速找到原因：统一请求日志与 `request_id` 贯穿、指标与分位数（P95/P99）、并发量与吞吐量、统一告警（替换 `payload_alert` 恒 nil 的占位）、日志集中脱敏、错误诊断与 Token 差异分析、供应商/账号/用户/资源池统计、日志保留与归档、运营仪表盘。

### 1.2 范围

**纳入本阶段**
- 统一请求日志：`request_logs` 增加 `request_id`、`protocol`、`upstream_model`、`upstream_status`、`retry_count`、`error_reason`、`first_token_at` 等缺失指标列；全链路（入口 → 调度 → 上游 → 计费 → 响应）透传同一 `request_id`。
- 结构化日志：系统/请求/上游调用/调度/计费/安全审计/管理员操作/Worker 日志；统一级别、字段、脱敏、轮转与空间控制。
- 诊断：错误诊断、Token 差异分析（上游 usage vs 平台统计）、首 Token 延迟、请求耗时分解（recv_at/sent_at/resp_at 已有）。
- 指标：总请求量、成功率、失败率、平均延迟、P95/P99、首 Token 延迟、吞吐量、并发量、各供应商/渠道/账号成功率、模型使用量、用户消费量、资源池成本、计费异常。
- 告警：`alerts` 表 + 规则评估（阈值/持续时间/抑制/恢复），管理端查询与确认；`payload_alert` 改为真实数据源。
- 日志保留策略与归档：按类型/级别配置保留天数、归档到文件/对象存储、清理任务。
- 集中脱敏：`request_body` 落盘/落库、`debug.log`、上游错误体、接口回显统一脱敏。
- 运营仪表盘：补齐多维筛选（时间范围、用户、模型、供应商、账号）。
- 管理端路由统一登记（当前 110 文件 246 路由、无统一路由注册的问题）：建立路由元数据注册表（与阶段 7 RBAC 的 `perm` 合并）。

**不纳入本阶段**（列入后续）
- Worker 框架化与任务持久化（阶段 9）；本阶段告警/清理先由现有巡检池（`scheduler_pool.go`）挂载，接口按 Worker 任务形态预留。
- 多实例指标聚合与分布式限流（阶段 10）。
- 外部监控系统接入（Prometheus 等）列为后续，本阶段先提供内部指标接口 + 结构化日志。

### 1.3 依赖
- 阶段 7 的 `request_id` 生成/透传约定（若阶段 7 先落地，直接复用；否则本阶段定义并由阶段 7 使用）。
- 现有 `request_logs`、`usage_daily`、`usage_totals`、`balance_logs`、`balance_audit_logs`、`source_health.go`、`logging_pending.go`、`payload.go`、`scheduler_pool.go`。
- 配置中心/`settings` 键值用于告警规则与保留策略。

## 2. 任务清单（可交付 / 可验收）

| 编号 | 任务 | 交付物 | 验收方式 |
|---|---|---|---|
| T8.1 | `request_id` 全链路 | 入口中间件生成/透传（请求头 `X-Request-Id` 可继承但校验格式）；`request_logs.request_id` 列 + 索引；`debug.log`/审计/告警均带 | 同一请求日志、debug.log、审计行、告警记录 `request_id` 一致 |
| T8.2 | 请求日志字段补齐 | 迁移新增 `protocol`、`upstream_model`、`retry_count`、`error_reason`、`upstream_status`、`concurrency_at_start` 等 | 迁移幂等；新请求字段非空/合理；旧数据默认值 |
| T8.3 | 结构化日志规范 | `internal/app/structuredlog.go`：统一 JSON 行格式（time/level/component/request_id/user_id/key_id/model/source_id/event/fields）；按类型分文件/分表；级别过滤 | 单测格式；日志可按 `request_id` 串联 |
| T8.4 | 上游调用/调度/计费日志 | 调度决策、重试、模型映射、上下文预算、思考参数、Usage 差异、错误转换摘要落结构化日志（脱敏、默认不存完整提示词） | 集成：一次失败重试请求可还原完整链路 |
| T8.5 | 指标聚合表 | `metrics_minute`（分钟级：总量/成功/失败/延迟和/延迟分桶/P95/P99/首 token/并发峰值/token/成本，维度：model/source/account/user）；`metrics_hourly`/`metrics_daily` 汇总 | 聚合任务幂等；与明细抽样核对一致 |
| T8.6 | P95/P99 计算 | 延迟直方图分桶（固定桶边界，可配置）或 T-Digest；聚合时计算分位数；接口返回 | 单测分位计算；与离线 SQL 抽样对比误差可接受 |
| T8.7 | 并发量指标 | 入口计数（复用阶段 7 并发计数）+ 定时采样写 `metrics_minute.max_concurrency`/`avg_concurrency`；按实例标签 | 压测时并发峰值与实际一致 |
| T8.8 | 吞吐量指标 | 按分钟/小时请求数、token 数；仪表盘展示 | 与 `request_logs` 分钟聚合一致 |
| T8.9 | 错误诊断 | 错误分类聚合（上游超时/限流/鉴权/模型不存在/客户端取消/本地拦截）；按错误类型下钻到样本 `request_id` | 接口返回分类计数与样本；脱敏 |
| T8.10 | Token 差异分析 | 对比上游 usage 与平台统计/计费 token（`request_logs` vs 上游原始 usage），标记差异超阈值记录；报表与告警 | 单测差异计算；样本核对 |
| T8.11 | 首 Token 延迟 | 已有 `ttft_ms` 纳入指标与分位数；非流式标记 `-1` 不参与分位 | 指标口径一致 |
| T8.12 | 供应商/渠道/账号统计 | 基于 `metrics_*` 与 `source_health.go` 输出成功率、延迟、健康状态；账号健康统计（冷却/连续失败/限流） | 仪表盘接口返回；与现有健康数据一致 |
| T8.13 | 用户消费/资源池成本统计 | 按用户/模型/源聚合消费与估算成本（只读，不改账务）；与 `usage_daily`、`balance_logs` 对账口径说明 | 接口返回；抽样核对 |
| T8.14 | 告警系统 | `alerts` + `alert_rules` 表；规则评估任务（阈值、持续窗口、抑制、恢复、去重）；管理端告警列表/确认/规则配置；`payload_alert` 改为读取真实状态（`PayloadAlertGet`） | 单测规则；集成：触发→告警→恢复；仪表盘不再恒 nil |
| T8.15 | 日志保留策略 | 按类型/级别配置保留天数（`settings`）；清理任务分批删除（复用 `logretention.go` 分批模式）；存储空间上限保护 | 单测；清理任务可 dry-run；不影响账务审计日志 |
| T8.16 | 日志归档 | 归档任务：过期请求载荷/日志压缩归档到 `runtime/archive/` 或对象存储（可配置），记录归档索引；归档后可查 | 单测；归档文件可校验读取；失败不影响主流程 |
| T8.17 | 集中脱敏 | `internal/app/redact.go` 扩展并接入：`request_body` 落盘/落库前、`upstream_error`、结构化日志、接口回显、告警 detail | 单测 + grep 确认无明文密钥/密码；抽样检查载荷文件 |
| T8.18 | 运营仪表盘 | 多维筛选（时间范围、用户、模型、供应商、账号）；总览+趋势+分位+错误+告警卡片；数据源优先 `metrics_*` 与日汇总 | 接口测试；空数据不报错；筛选维度组合正确 |
| T8.19 | 管理端统一路由注册 | 路由元数据注册表（route → handler/perm/ro/pub/审计/指标标签），替换分散登记；启动自检覆盖所有路由 | 自检通过；新增路由只需登记一处；现有 246 路由行为不变 |
| T8.20 | 指标/日志接口权限 | 所有管理端监控接口受阶段 7 RBAC 控制（只读权限点），敏感维度（提示词摘要/上游错误）按角色可见性脱敏 | 越权测试 |

## 3. 关键数据结构 / 表变更

### 3.1 `request_logs` 增列（缺失指标字段）

```sql
ALTER TABLE `request_logs`
  ADD COLUMN `request_id` varchar(64) NOT NULL DEFAULT '' COMMENT '全链路请求ID',
  ADD COLUMN `protocol` varchar(16) NOT NULL DEFAULT '' COMMENT '客户端协议 openai/anthropic/responses 等',
  ADD COLUMN `upstream_model` varchar(100) NOT NULL DEFAULT '' COMMENT '实际上游模型',
  ADD COLUMN `upstream_status` int(11) NOT NULL DEFAULT '0' COMMENT '上游返回状态分类（独立于 status_code）',
  ADD COLUMN `retry_count` int(11) NOT NULL DEFAULT '0' COMMENT '上游重试次数',
  ADD COLUMN `error_reason` varchar(64) NOT NULL DEFAULT '' COMMENT '归一化错误原因',
  ADD COLUMN `concurrency_at_start` int(11) NOT NULL DEFAULT '0' COMMENT '请求开始时的并发数',
  ADD INDEX `idx_request_id` (`request_id`),
  ADD INDEX `idx_model_time` (`model`,`created_at`),
  ADD INDEX `idx_source_time` (`source_id`,`created_at`);
```

已有 `ttft_ms`、`response_ms`、`recv_at`/`sent_at`/`resp_at`、`cost`、`cached_tokens`、`source_key_id`、`session_fp`、`client_ip` 等直接复用。注意 `request_logs` 生产数据量约 1.2GB（见 `migrate_probe.go` 注释），加列需低峰/评估 MDL 锁。

### 3.2 指标表

```sql
CREATE TABLE IF NOT EXISTS `metrics_minute` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `minute` datetime NOT NULL COMMENT '分钟桶（UTC/站点时区统一，按配置）',
  `model` varchar(100) NOT NULL DEFAULT '',
  `source_id` int(10) unsigned NOT NULL DEFAULT '0',
  `source_key_id` int(10) unsigned NOT NULL DEFAULT '0',
  `user_id` int(10) unsigned NOT NULL DEFAULT '0',
  `protocol` varchar(16) NOT NULL DEFAULT '',
  `total` int(11) NOT NULL DEFAULT '0',
  `ok` int(11) NOT NULL DEFAULT '0',
  `fail` int(11) NOT NULL DEFAULT '0',
  `latency_sum_ms` bigint(20) NOT NULL DEFAULT '0',
  `ttft_sum_ms` bigint(20) NOT NULL DEFAULT '0',
  `ttft_count` int(11) NOT NULL DEFAULT '0',
  `prompt_tokens` bigint(20) NOT NULL DEFAULT '0',
  `completion_tokens` bigint(20) NOT NULL DEFAULT '0',
  `cached_tokens` bigint(20) NOT NULL DEFAULT '0',
  `cost` decimal(14,6) NOT NULL DEFAULT '0.000000',
  `max_concurrency` int(11) NOT NULL DEFAULT '0',
  `avg_concurrency` decimal(10,2) NOT NULL DEFAULT '0.00',
  `histogram` text COMMENT '延迟直方图分桶计数 JSON',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_dim_minute` (`minute`,`model`,`source_id`,`source_key_id`,`user_id`,`protocol`),
  KEY `idx_minute` (`minute`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='分钟级请求指标';

CREATE TABLE IF NOT EXISTS `metrics_hourly` LIKE `metrics_minute`;
CREATE TABLE IF NOT EXISTS `metrics_daily` LIKE `metrics_minute`;
```

（`metrics_hourly/daily` 可简化为 `minute` 替换为 `hour`/`day` 列，实际实现按聚合键重建，避免 `LIKE` 产生同名唯一键语义混乱。）

### 3.3 告警表

```sql
CREATE TABLE IF NOT EXISTS `alert_rules` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `name` varchar(100) NOT NULL,
  `metric` varchar(64) NOT NULL COMMENT '如 error_rate / p95_ms / provider_fail_rate / billing_anomaly / payload_degraded',
  `dimension` varchar(128) NOT NULL DEFAULT '' COMMENT '筛选维度 JSON，如 {"source_id":3}',
  `operator` varchar(8) NOT NULL COMMENT 'gt/gte/lt/lte',
  `threshold` decimal(14,4) NOT NULL,
  `window_sec` int(11) NOT NULL DEFAULT '300',
  `for_sec` int(11) NOT NULL DEFAULT '60' COMMENT '持续满足多久才触发',
  `severity` tinyint(4) NOT NULL DEFAULT '2',
  `enabled` tinyint(4) NOT NULL DEFAULT '1',
  `cooldown_sec` int(11) NOT NULL DEFAULT '600' COMMENT '重复告警抑制间隔',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_enabled` (`enabled`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='告警规则';

CREATE TABLE IF NOT EXISTS `alerts` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `rule_id` int(10) unsigned NOT NULL,
  `fingerprint` varchar(128) NOT NULL COMMENT '规则+维度指纹，用于去重/恢复',
  `status` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=firing 1=ack 2=resolved',
  `severity` tinyint(4) NOT NULL DEFAULT '2',
  `value` decimal(14,4) NOT NULL DEFAULT '0',
  `threshold` decimal(14,4) NOT NULL DEFAULT '0',
  `summary` varchar(255) NOT NULL DEFAULT '',
  `detail` text COMMENT '脱敏上下文 JSON',
  `sample_request_id` varchar(64) NOT NULL DEFAULT '',
  `fired_at` datetime NOT NULL,
  `acked_by` int(10) unsigned DEFAULT NULL,
  `acked_at` datetime DEFAULT NULL,
  `resolved_at` datetime DEFAULT NULL,
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_status_time` (`status`,`fired_at`),
  KEY `idx_fingerprint` (`fingerprint`,`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='告警事件';
```

`payload_alert`：`admindashroute.go:43` 与 `adminlogs.go:99` 的恒 `nil` 改为调用 `s.App.PayloadAlertGet()`（`internal/app/payload.go:366` 已存在），并在告警评估任务中为 `payload_degraded` 生成告警。

### 3.4 归档与保留

```sql
CREATE TABLE IF NOT EXISTS `log_archive_index` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `archive_type` varchar(32) NOT NULL COMMENT 'request_logs / payload / debug_log',
  `period_start` datetime NOT NULL,
  `period_end` datetime NOT NULL,
  `path` varchar(255) NOT NULL COMMENT '归档文件相对路径',
  `rows` bigint(20) NOT NULL DEFAULT '0',
  `bytes` bigint(20) NOT NULL DEFAULT '0',
  `checksum` varchar(64) NOT NULL DEFAULT '',
  `status` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=完成 0=失败',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_type_period` (`archive_type`,`period_start`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日志归档索引';
```

保留策略配置键（`settings`）：`log_retention_days`（按类型 JSON：request_logs/payload/debug_log/structured_log）、`log_archive_enabled`、`log_archive_dir`、`log_max_bytes`。账务与审计日志（`balance_audit_logs`、`admin_audit_logs`、`risk_events`）不纳入自动清理（禁止事项与资金审计要求）。

## 4. 接口与流程改造点

### 4.1 `request_id` 透传

- 入口：`Handler()` 外层中间件（`server.go:84` 的 `recoverPanic(debugCapture(securityHeaders(bodyLimit(mux))))` 链）最外层生成 `request_id`，写入 `r.Context()` 与响应头 `X-Request-Id`；若请求带 `X-Request-Id` 且符合 `[A-Za-z0-9_-]{8,64}` 则沿用（便于客户端串联），否则生成随机 16 字节十六进制。
- 日志：`logging_pending.go:BeginPendingLog` 插入时写 `request_id`；`LogRequest`/`MarkLogSent` 同链路；`AppendDebugLog` 的 `DebugLogEntry` 增 `RequestID` 字段；管理审计、风险事件、告警 detail 均带。
- 上游调用：不向上游泄露内部 `request_id`（除非上游协议要求），仅内部链路使用。

### 4.2 结构化日志

新增 `internal/app/structuredlog.go`，格式一行一个 JSON：
```json
{"time":"...","level":"info","component":"scheduler","request_id":"...","user_id":1,"key_id":2,"model":"...","source_id":3,"event":"retry","fields":{...}}
```
- 文件：`runtime/logs/app-YYYY-MM-DD.log`（按天轮转，单文件大小上限 + 保留天数）；`debug.log` 保留现有格式但补 `request_id` 并走统一清洗。
- 级别：`debug/info/warn/error`，`settings` 配置；生产默认 `info`。
- 类型（component）：`system`、`request`、`upstream`、`scheduler`、`billing`、`security`、`admin_audit`、`worker`。
- 禁止：完整提示词、完整 API Key、上游凭据、密码明文（禁止事项 20）；只记摘要/哈希/前缀。

### 4.3 日志写入链路

现有 `request_logs` 写入分三步：`BeginPendingLog` → `MarkLogSent` → `LogRequest`（`logging_pending.go`）。改造：
- 入口 `BeginPendingLog` 写 `request_id`、`protocol`、`concurrency_at_start`；
- 调度/重试阶段更新 `retry_count`、`upstream_model`、`source_id`/`source_key_id`（已有 `source_key_note` 链路）；
- 结束 `LogRequest` 写 `status`、`error_reason`、`upstream_status`、`ttft_ms`、`response_ms`、`cost`；
- 计费回写保持 `logging_cost.go:writeRequestLogCost` 不变，仅通过 `request_id` 关联。

### 4.4 指标聚合任务

- 触发：现有巡检池（`scheduler_pool.go`）新增任务 `metrics_rollup`，每分钟聚合上一分钟；小时/日任务聚合汇总。
- 数据源：优先读 `request_logs`（按 `created_at`/`recv_at` 分钟桶），或入口内存计数器增量累加（减少大表扫描）；实现选增量内存计数 + 定期落库，启动时从 DB 回补。
- 幂等：以 `(minute, 维度)` 唯一键 `INSERT ... ON DUPLICATE KEY UPDATE`，重跑不重复计数。
- 分位数：延迟直方图固定桶（如 10ms/50ms/100ms/250ms/500ms/1s/2s/5s/10s/30s/60s/+Inf），聚合时按桶计数估算 P95/P99（并记录桶边界，接口注明近似）；需要精确时可用样本分位查询（限制时间范围）。
- 并发量：入口原子计数 `atomic.Int64`，每 10s 采样写入当分钟 `max_concurrency`/`avg_concurrency`。

### 4.5 告警评估任务

- 每 30s 评估 `alert_rules`（`enabled=1`）：读取最近窗口指标（`metrics_minute` 或实时内存），满足 `operator/threshold` 且持续 `for_sec` 才触发。
- 去重：`fingerprint = rule_id + 维度 JSON 哈希`；同指纹已有 `firing` 则更新 `value`，处于 `cooldown_sec` 内不重复插入；恢复时置 `resolved`。
- 内置规则（默认禁用/可配置）：错误率、P95 延迟、首 Token 延迟、供应商失败率、账号连续失败、计费异常（Token 差异超阈值）、`payload_degraded`、并发逼近上限。
- 通知：本阶段先写 `alerts` 表 + 管理端未读计数；邮件/Webhook 通知列为后续（阶段 9 告警任务）。

### 4.6 错误诊断与 Token 差异

- 错误诊断接口：按 `error_reason`/`upstream_status` 聚合最近 N 小时计数，返回每类样本 `request_id`（脱敏），支持按模型/源/账号筛选。
- Token 差异：在 `LogRequest` 时比较上游返回 usage（`prompt_tokens`/`completion_tokens`/`cached_tokens`）与平台记录值；差异超过阈值（比例或绝对值）写结构化日志 `billing` + 可选 `risk_events`/告警。注意不改计费金额，只标记差异。

### 4.7 统一路由注册

现状：`internal/httpsrv/adminapi_handlers.go` 已有 `adminHandlers` 权威表 + `registerAdminRoutes` 合并分表（启动自检 `assertAdminRoutes` 要求 ≥100 条）；用户端 `userapi_handlers.go` 类似；但缺统一元数据（权限、审计、指标标签）。
改造：定义 `RouteMeta`（route、handler、ro、pub、perm、audit、metric_label、sensitive），管理端/用户端共用注册器；`handleAdminAPI` 从元数据取 `perm`/`audit`；自检：重复登记 panic、缺失 handler panic、无权限点 panic。保持现有 `route=...` 分发兼容，不改前端调用方式。

### 4.8 运营仪表盘

扩展现有 `adminDashboard`（`admindashroute.go`/`admindashboard.go`）与日志查询（`admin-logs-query.go`）：
- 新增/扩展路由：`dashboard_metrics`（多维筛选：`from/to/model/source_id/account_id/user_id`）、`alerts_list`、`alert_ack`、`alert_rules_get/set`、`diagnose_errors`、`token_diff`、`metrics_export`（可选）。
- 数据源优先 `metrics_hourly/daily`（时间范围大时），最近 1-6 小时可读 `metrics_minute`；分位数取对应指标；并发/吞吐展示分钟曲线。
- 空数据返回零值结构，不报错；查询参数白名单校验，防注入（参数绑定）。
- 管理端只读路由登记 `ro:true` 与只读权限点；告警确认/规则修改为写路由（POST + CSRF + RBAC + 审计）。

## 5. 文件落点与现有代码边界

### 5.1 新增文件
| 文件 | 职责 |
|---|---|
| `internal/app/requestid.go` | 生成/校验/上下文透传 `request_id` |
| `internal/app/structuredlog.go` | 结构化日志写入、级别、轮转、脱敏入口 |
| `internal/app/migrate_observability.go` | `request_logs` 新列、`metrics_*`、`alert_rules`、`alerts`、`log_archive_index` 迁移 |
| `internal/app/metrics.go` | 指标计数/直方图/聚合计算（纯函数部分） |
| `internal/app/metrics_rollup.go` | 分钟/小时/日聚合任务（挂巡检池） |
| `internal/app/alerts.go` | 告警规则评估、触发/去重/恢复 |
| `internal/app/diagnose.go` | 错误分类聚合、Token 差异计算 |
| `internal/app/archive.go` | 日志归档与保留清理（复用 `logretention.go` 分批模式） |
| `internal/httpsrv/adminmetrics.go` | 仪表盘指标/诊断/Token 差异接口 |
| `internal/httpsrv/adminalerts.go` | 告警列表/确认/规则配置接口 |
| `internal/httpsrv/adminroutemeta.go` | 统一路由元数据注册（或并入 `adminapi_handlers.go`，按 `file-organization` 决定） |
| `internal/httpsrv/*_observability_test.go` | 指标/告警/归档/脱敏/诊断测试 |

### 5.2 修改文件
| 文件 | 改动 |
|---|---|
| `internal/httpsrv/server.go` | 外层中间件生成/透传 `request_id`；`handleHealth` 已由阶段 7 收敛 |
| `internal/app/logging_pending.go` / `logging.go` / `logging_rowvals.go` / `logging_rowwrite.go` | 写入新列、`request_id` |
| `internal/app/logging_payload.go` / `payload.go` | 落盘前集中脱敏；`payload_alert` 接入告警评估 |
| `internal/httpsrv/admindashroute.go` / `adminlogs.go` | `payload_alert` 改真实值；仪表盘扩展 |
| `internal/httpsrv/debuglog.go` | `DebugLogEntry` 增 `request_id`；写入前清洗（与阶段 7 共用） |
| `internal/app/redact.go` | 集中脱敏规则扩展并接入各落盘点 |
| `internal/app/scheduler_pool.go` | 挂载 `metrics_rollup`、`alert_eval`、`log_archive`、`log_retention` 任务 |
| `internal/app/logretention.go` | 按类型/级别配置与归档联动 |
| `internal/install/schema_gen.go` | 新装 schema 同步 |
| `internal/httpsrv/adminapi_handlers.go` | 注册新路由 + 元数据 `perm`/`audit` |
| `internal/httpsrv/admin-logs-query.go` / `admin-logs-render.go` | 支持 `request_id` 筛选与展示；敏感字段按角色脱敏 |
| `internal/httpsrv/v1common.go` / `chat_preflight.go` | 并发计数、入口指标计数挂载 |

### 5.3 代码边界约束
- 不改计费金额与账务语义（禁止事项 3、4）；Token 差异只标记不改扣费。
- 不把 Redis 作为唯一指标/告警数据来源（禁止事项 17）；指标持久化在 MySQL，内存仅作增量缓冲。
- 不默认永久保存完整提示词与凭据（3.12 要求）；载荷与日志按保留策略清理/归档。
- 脱敏必须在写入前完成，接口回显按角色分档（管理员看完整脱敏后信息，普通用户只看自己的且脱敏）。
- 禁止事项 23/24：文档与代码同步，每项有测试验证。

## 6. 测试清单

### 6.1 单元测试
- `request_id`：生成格式、继承合法头、拒绝非法头、上下文读取。
- 直方图/分位数：桶计数、P95/P99 近似计算、边界值。
- 指标聚合：增量累加、幂等 upsert、维度组合、跨分钟重置。
- 告警规则：阈值/持续窗口/冷却/恢复/去重；`payload_degraded` 触发。
- Token 差异：一致不标记、超阈值标记、缺失 usage 处理。
- 错误分类：上游超时/429/401/模型不存在/客户端取消归一化。
- 脱敏：请求体字段（api_key、authorization、password、token、messages 摘要）、上游错误体、日志文本。
- 归档：压缩/校验和/索引写入；保留清理 dry-run；账务审计表不被清理。

### 6.2 集成测试
- 一次完整请求（成功/失败/重试/流式中断）→ `request_logs` 字段完整、`request_id` 在 debug.log 与结构化日志一致。
- 聚合任务运行后 `metrics_minute` 与 `request_logs` 抽样一致；P95/P99 与离线计算误差在预期内。
- 压测并发：`max_concurrency` 记录与实际并发峰值一致。
- 告警全流程：构造错误率/延迟超阈值 → 生成告警 → 冷却内不重复 → 恢复 resolved。
- 仪表盘接口：各筛选维度组合、空数据、权限越权（无只读权限 403）。
- 日志保留/归档：过期数据被归档并可读，索引记录完整，主表清理不影响账务审计。

### 6.3 回归
- 现有日志页查询、仪表盘统计（`today_ok`/`total_ok`/`trend`）行为不变或只增字段。
- 现有 `payload` 落盘/读取与降级逻辑不变（仅增脱敏与真实告警）。
- 现有 `usage_daily` 回填与 `request_logs` 依赖查询（`admin-logs-*`、`userlogs`、`cross` 统计）不因新列/索引破坏。

## 7. 验收标准
1. 每次请求有唯一 `request_id`，贯穿 `request_logs`、debug.log、结构化日志、管理审计、风险事件、告警样本。
2. 3.11 要求的请求字段与指标全部可查询：总请求量、成功率、失败率、平均延迟、P95/P99、首 Token 延迟、吞吐量、并发量、供应商/渠道/账号成功率、模型使用量、用户消费量、资源池成本、计费异常。
3. 仪表盘支持时间范围、用户、模型、供应商、账号筛选，数据与明细抽样核对一致。
4. 告警规则可配置、可触发、可确认、可恢复；`payload_alert` 不再是恒 nil。
5. 日志保留策略按类型/级别生效，归档可校验可查询；账务与审计日志不被自动清理。
6. 请求体落盘/落库、上游错误、日志、接口回显全部经集中脱敏，抽样无明文密钥/密码/完整提示词默认长期保存。
7. 管理端路由元数据统一登记，启动自检覆盖全部路由，权限/审计元数据生效。
8. 新增接口受 RBAC 控制，越权测试通过。
9. `go test ./...` 全绿；新增测试运行结果记录。
10. 文档与代码一致。

## 8. 风险与回滚

| 风险 | 影响 | 缓解 / 回滚 |
|---|---|---|
| `request_logs` 大表加列/加索引 MDL 锁 | 线上写阻塞 | 低峰执行、评估锁等待、必要时先加可空列不加索引再分批建索引；回滚为删列/删索引（先确认无依赖） |
| 指标聚合扫描大表 | DB 负载升高 | 增量内存计数 + 定期落库；聚合任务限流、按分钟分批；可关闭任务回退到按需查询 |
| 结构化日志量过大占磁盘 | 磁盘满 | 级别过滤、按天轮转、单文件上限、保留天数、空间上限保护；可降级只记 warn/error |
| 告警风暴 | 运维噪声 | 持续窗口 `for_sec`、冷却 `cooldown_sec`、指纹去重、默认规则禁用 |
| 脱敏过严影响排障 | 定位困难 | 管理员角色可见脱敏后完整摘要；保留请求体哈希与关键统计；脱敏规则可配置 |
| 归档任务失败/占用 IO | 影响主流程 | 异步低优先级、分批、失败重试并记录索引；失败不影响在线请求与清理前校验 |
| 新列/索引影响现有查询计划 | 查询变慢 | 索引按实际查询路径添加，上线前 `EXPLAIN` 核对；可先观察再建索引 |
| 统一路由元数据改造遗漏 | 路由 404/权限错 | 启动自检 panic 覆盖；保留旧 `adminHandlers` 兼容映射，灰度切换 |

回滚原则：聚合/告警/归档任务均可通过配置开关单独关闭，关闭后系统退回现有按需查询模式；schema 变更独立迁移，回滚前确认无代码引用。

## 9. 预计改动文件清单

**新增（约 12 个）**：`internal/app/{requestid,structuredlog,migrate_observability,metrics,metrics_rollup,alerts,diagnose,archive}.go`、`internal/httpsrv/{adminmetrics,adminalerts,adminroutemeta}.go`、`internal/httpsrv/*_observability_test.go`。

**修改（约 14 个）**：`internal/httpsrv/{server,admindashroute,admindashboard,adminlogs,admin-logs-query,admin-logs-render,debuglog,adminapi_handlers,v1common,chat_preflight}.go`、`internal/app/{logging_pending,logging,logging_rowvals,logging_rowwrite,logging_payload,payload,redact,scheduler_pool,logretention}.go`、`internal/install/schema_gen.go`（实际以 `kb_graph impact` 结果为准）。

## 10. DoD（完成定义）
- 任务清单 T8.1-T8.20 全部完成并有对应测试证据。
- 验收标准 1-10 逐条验证通过，测试命令与结果记录在提交说明。
- 新函数/新文件已完成「已有实现」检索，无重复实现（如复用 `PayloadAlertGet`、`logretention.go` 分批模式、`scheduler_pool.go` 巡检池）。
- 未触碰计费规则、账务金额语义与生产数据（禁止事项 1-6）。
- 变更已通过 `check-code-gate.sh --changed-only` 与 `pre-commit-check.sh`。
- 本文档与实际实现保持一致；偏差在文档中更新。

## 11. 实施验收记录（2026-12-26）

阶段 8 任务 T8.1–T8.20 已落地（任务树 `tree-7d349285ddbdceff`），详见 [ADR 0008](../../adr/0008-phase8-observability.md)。

### 11.1 交付清单
- **request_id 全链路 (T8.1)**：沿用 `internal/observability.RequestIDMiddleware`；`DebugLogEntry.RequestID` 各采集点带入；`LogParams.RequestID` 写 `request_logs.request_id`；`BeginPendingLog` 同写。
- **请求日志指标列 (T8.2)**：`migrate_observability.go` 加 `protocol/upstream_model/upstream_status/retry_count/error_reason/concurrency_at_start` 6 列 + `idx_model_time`、`idx_source_time` 2 索引，`currentSchemaVersion=2026122602`；`errorreason.go` 归一化错误原因；`observability_fields.go` 取入站协议/上游模型/重试数/上游状态。
- **结构化日志与脱敏 (T8.3/T8.4/T8.17)**：`structuredlog.go` + `structuredlog_bridge.go`（单行 JSON、按天轮转、级别过滤、敏感键脱敏、控制字符转义），`LogRequest` 末尾调 `LogRequestStructured`；`redact.go` 新增 `RedactJSONForLog`/`RedactUpstreamError`/`redactPayloadPtrs` 并接入 `payload.go`/`logging_payload.go`。
- **指标与分位 (T8.5–T8.8/T8.11)**：`metrics.go`（固定延迟桶直方图、`Percentile`、`MetricAgg`）、`metrics_rollup.go`（分钟重算幂等 upsert、小时/日汇总）、`concurrency_metrics.go`（10s 并发采样）；`concurrency.go` 增 `globalConcActive` 并在占用/释放增减；巡检池挂 `metrics_rollup`。
- **告警系统 (T8.14)**：`alerts.go`（`EvalOperator`/`AlertFingerprint`/`for_sec`/冷却/恢复/去重/规则校验）、`adminalerts.go` + 4 条路由（`risk:read|write`）；`payload_alert` 在 `admindashroute.go`/`adminlogs.go` 改为 `PayloadAlertGet()`；巡检池挂 `alert_eval`。
- **日志保留与归档 (T8.15/T8.16)**：`logretention.go` 按类型保留策略 + `ProtectedAuditTables()` + `PurgeExpiredLogsDryRun`；`archive.go` gzip JSONL 归档 + sha256 + `log_archive_index`，先校验后删行，`VerifyArchiveFile`；巡检池挂 `log_archive`（heavy）。
- **诊断与多维统计 (T8.9/T8.10/T8.12/T8.13/T8.18)**：`diagnose.go`（`ErrorClassBucket`/`ComputeTokenDiff`/`DiagnoseErrors`/`TokenDiffReport`/`ProviderAccountStats`/`UsageCostStats`）、`dashboard_metrics.go`（总览+按模型/源/账号/协议+P95）、`adminmetrics.go` + 5 条只读路由（`audit:read`）。
- **统一路由与权限 (T8.19/T8.20)**：沿用阶段 7 `adminRoute{h,ro,pub,perm}` + `permCode` + `assertAdminPerms` 启动自检；新增路由均显式 `perm`/`ro`，受 RBAC 控制。

### 11.2 验收证据
- `go build ./internal/...`、`go vet ./internal/app/ ./internal/httpsrv/` 通过。
- `go test ./internal/app/ ./internal/httpsrv/ ./internal/config/ ./internal/risk/ ./internal/observability/ -count=1 -p 4` 全绿（app 14.3s、httpsrv 1.9s、config/risk/observability 均通过）。
- `check-code-gate.sh --changed-only` 通过（长注释清零、无结构违规、无重复函数）。
- `check-kb-sync.sh` 由 `s8-wiki` 同步后通过。
- `.gitignore` 追加阶段 8 测试白名单 11 项。

### 11.3 遗留（不阻断）
- `metrics_rollup`/`alert_eval`/`log_archive` 默认关闭，需在 settings 开启。
- Token 差异当前以 `est_prompt_tokens` 为代理指标（上游原始 usage 未落库，口径已在结果注明）。
- 结构化日志桥接未含 `cost`（`cost` 由 `logging_cost.go` 单独回写）。
- 管理端仪表盘/告警前端页面未在本阶段补；告警邮件/Webhook 通知留阶段 9；多实例指标聚合留阶段 10。
