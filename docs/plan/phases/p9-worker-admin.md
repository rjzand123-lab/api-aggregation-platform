# 阶段 9：Worker 与后台管理完善 — 详细实施文档

> 依据：`docs/plan/aiapigo-implementation-plan.md` 3.15、第九章「阶段 9」、第十章、第十三章、第十四章。
> 前置：阶段 1（模块边界、统一配置/日志/Request ID、迁移版本表与回滚）、阶段 8（监控指标与告警通道；未交付时以日志与管理页查询兜底，任务接口不变）。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go 1.27，零外部依赖，`internal/app` + `internal/httpsrv` 为主）。
> 性质：实施文档（本阶段设计，不改业务代码）。

---

## 1. 目标与范围

### 1.1 目标

把进程内 ticker 驱动的零散维护任务升级为**持久化、可重试、幂等、带租约、可观测、可手动干预**的 Worker 任务中心；同时收口管理后台模块注册、动态配置 schema、操作审计与任务监控，使运营能力在单实例与多实例下行为一致。

### 1.2 范围（本阶段做）

| 编号 | 事项 | 对应计划任务 | 说明 |
|---|---|---|---|
| S9.1 | Worker 任务框架与注册表 | 任务 1 | 新增 `internal/worker`：定义、调度、执行、取消、panic 隔离 |
| S9.2 | 任务持久化 | 2 | 新增 `worker_jobs`、`worker_runs`；进程重启不丢任务 |
| S9.3 | 任务重试 | 3 | 指数退避 + 抖动 + 最大次数 + 错误摘要 |
| S9.4 | 任务幂等 | 4 | 调度槽位去重键（唯一约束）+ 业务幂等键 |
| S9.5 | 多实例任务协调 | 5 | 事务内行锁领取、并发上限、租约回收；阶段 10 做部署验证与加固 |
| S9.6 | 健康检查任务 | 6 | 上游/账号/供应商健康探测、冷却恢复的定时包装 |
| S9.7 | 统计任务 | 7 | usage 汇总、刷新与校验（复用阶段 6/8 口径） |
| S9.8 | 对账任务 | 8 | 定时调用阶段 6 对账实现，落执行结果并触发告警 |
| S9.9 | 套餐过期任务 | 9 | 套餐/权益/额度包过期、暂停（复用现有过期实现） |
| S9.10 | 清理任务 | 10 | 日志、违规留证、限流计数、未支付订单等清理统一登记、独立超时 |
| S9.11 | 告警任务 | 11 | 死信、对账差异、数据校验差异经阶段 8 通道发送，带重试与去重 |
| S9.12 | 管理后台模块整合 | 12 | 246 条路由收口为业务域模块注册，单一映射表 + 菜单/权限/审计元数据 |
| S9.13 | 统一配置管理 | 13 | 动态配置项 schema 注册：类型、默认值、范围、分组、校验、缓存失效 |
| S9.14 | 操作审计 | 14 | 写操作统一落 `admin_audit_logs`，敏感字段脱敏 |
| S9.15 | 任务监控 | 15 | 管理端任务页 + 指标 + 手动立即执行/重试/禁用 |
| S9.16 | 后台管理模块覆盖对照（补第七章） | 第七章 | 按计划书 7.1 模块清单（用户/密钥/渠道/账号/模型/调度/会话/计费/套餐/日志/监控/配置/安全/插件/Worker）逐项给出管理入口与页面归属，缺项登记 |

### 1.3 不在本阶段范围

- 共享会话、分布式限流、跨实例缓存失效、启动迁移并发锁、备份恢复、故障演练（阶段 10）。
- 插件注册与外部进程协议（阶段 11）。
- 计费/账本/对账算法本身（阶段 6）；本阶段只做调度包装与结果展示。
- 管理端视觉与交互重做（按 `ui-design` 技能另行约束）；本阶段只提供后端路由/权限/审计元数据与菜单数据。

### 1.4 依赖

- 阶段 1：迁移版本表与回滚基线、统一配置加载、Request ID。
- 阶段 3/4：健康探测、账号冷却恢复、供应商状态查询函数（本阶段只包装调用，不重写算法）。
- 阶段 6：对账、结算、幂等键；对账任务直接复用。
- 阶段 8：告警通道与指标埋点；无则先落库并打日志。

---

## 2. 现状审计结论（本阶段必须解决）

| 编号 | 问题 | 证据 | 本阶段处理 |
|---|---|---|---|
| A1 | Worker 仅为进程内 ticker：订单池 30s、巡检池 1min，heavy 任务起 goroutine 并 `atomic.Bool` 防重入 | `internal/app/scheduler.go:27-69`、`internal/app/scheduler_pool.go:26-53,56-111,120-138`；`cmd/aiapigo/main.go:121-122,164` | S9.1/S9.2：改由 `worker.Runner` 驱动，状态落库 |
| A2 | 重启后当日未跑任务丢失，无任务状态、无重试/最大次数/失败原因/超时/死信/手动重跑 | `scheduler.go`、`scheduler_pool.go:140-157` 仅 panic 恢复与防重入；无任务表 | S9.2/S9.3/S9.15 |
| A3 | 除 `relay_cron`、`coding_ref` 本地文件锁外，任务无跨实例互斥 | `internal/app/scheduler_relay.go:26-96`（`runtime/relay-cron.lock`、`runtime/coding-ref.last` 均在本地 `RuntimeDir`） | S9.5：DB 行锁领取 + 幂等键；文件锁随迁移移除 |
| A4 | 无任务监控与告警；审计结论指出告警完全缺失（`payload_alert` 恒 nil） | `scheduler*.go` 仅 `log.Printf` | S9.11/S9.15 |
| A5 | 管理端 110 文件、246 路由靠文件名与三张 map 分表；无域模块/权限元数据 | `internal/httpsrv/adminapi_handlers.go:26,122,268`（`adminHandlers`/`Part2`/`Part3`）、`adminapi.go:38-80`、`server.go:47-49` 以 ≥100 panic 兜底 | S9.12 |
| A6 | 配置分散：`settings` KV + 代码常量 + 环境配置文件 + 前端硬编码选项，无 schema/校验/默认值单点 | `settings` 读写散落于 `adminsettings*.go`、`admincoresettings.go`、各业务函数 | S9.13 |
| A7 | 操作审计仅覆盖资金事件与少量 `log.Printf`，写操作无统一审计 | `internal/app/auditlog.go`、`internal/httpsrv/adminauditlogs.go`（查询 `balance_audit_logs`）、`adminpassword.go:45` | S9.14 |
| A8 | 任务实现与调度注册强耦合在 `Scheduler` 上，方法挂 `*Scheduler`，新增任务必须改 `scheduler_pool.go` | `scheduler_usage.go`、`scheduler_content.go`、`scheduler_tasks.go` 的 `maybe*` | S9.1：改为 `app` 方法 + `worker` 注册表单点登记 |

---

## 3. 任务清单（可交付 / 可验收）

| 任务 | 交付物 | 验收 | 依赖 |
|---|---|---|---|
| T9.1 | `internal/worker`：`Task`/`Registration`、`Runner`、`Store` 接口、调度循环 | 单测覆盖注册/调度/取消/panic 恢复；`go test ./internal/worker/...` 通过 | — |
| T9.2 | 迁移 `migrate_worker.go`：`worker_jobs`、`worker_runs` + 索引 | 空库建表通过；旧库升级幂等；重复执行无副作用 | 阶段 1 迁移框架 |
| T9.3 | 重试与退避：`attempt`、`max_attempts`、`backoff`、`dead`；错误摘要截断 | 单测注入时钟验证退避序列；达到上限进入 `dead` | T9.1,T9.2 |
| T9.4 | 幂等：`dedupe_key` 唯一约束；`dedupe_mode=slot/day/none`；手动触发独立键 | 同槽位重复入队只产生一行；并发入队只有一条有效执行 | T9.2 |
| T9.5 | 领取/租约/回收：事务行锁领取、并发上限、心跳续租、过期回收 | 双 Runner 并发测试：同一时刻每个 job 执行数 ≤ `concurrency`；进程中断后租约过期自动重排 | T9.2 |
| T9.6 | 健康检查类任务：`health_check`、`provider_status`、`account_cooldown_recover` | mock 上游测试：成功/失败/超时路径；失败进入重试 | T9.1 |
| T9.7 | 统计类任务：`flush_usage`、`stats_rollup`、`stats_verify` | 单测对比汇总前后用量差异；幂等重跑结果一致 | T9.1 |
| T9.8 | 对账任务：`reconcile_billing` 调用阶段 6 实现，差异写入结果并触发告警 | 造差异数据能检出；无差异时结果为空；重复执行幂等 | 阶段 6 |
| T9.9 | 套餐过期任务：`plan_expire`、`quota_reset`、`grant_expire` 包装 | 过期边界时间用例；重复执行不重复退款/不重复暂停 | 阶段 6 |
| T9.10 | 清理任务：`purge_expired_logs`、`purge_moderation`、`purge_rate_counters`、`purge_pay_orders`、`sweep_pending_logs` | 每项独立超时与并发；超时不阻塞订单池；清理范围有单测 | T9.1 |
| T9.11 | 告警任务：`alert_dispatch`；死信/对账/校验事件聚合与去重 | 失败任务产生一条告警；通道不可用时重试并按上限进死信 | 阶段 8 |
| T9.12 | 管理端路由收口为域模块注册；`adminHandlers` 由注册表派生；菜单、权限、审计元数据随路由登记 | 旧 246 条路由名与 `ro/pub` 全量等价（快照测试）；无重复登记；删除 `Part2/Part3` 手工分表 | T9.14 元数据 |
| T9.13 | `internal/settings`：配置 schema 注册表 + 校验 + 分组；管理端 `config_schema`/`config_get`/`config_set` | 非法类型/范围被拒；缺省值生效；写入落审计；未注册键读写策略有测试 | 阶段 1 配置 |
| T9.14 | `admin_audit_logs` 表 + 统一审计封装；写路由全覆盖 | 枚举所有非只读路由：每条都有审计分类；敏感字段不出现在记录中 | T9.12 |
| T9.15 | 管理端任务监控路由：`worker_jobs`、`worker_job_save`、`worker_job_toggle`、`worker_runs`、`worker_run_detail`、`worker_run_retry`、`worker_run_now`；指标 | 手动重跑/立即执行生成新 run 且可追踪 `retry_of`；禁用后不再入队；并发触发被限流 | T9.1~T9.5 |
| T9.16 | 旧调度器退役：删除 `Scheduler` 与两池循环、文件锁；`main.go` 接 Runner | grep 不到第二套 ticker 任务注册；旧任务名与新 job 映射表全覆盖 | T9.1~T9.10 |

---

## 4. 关键数据结构与接口

### 4.1 包与依赖边界

```
internal/worker/     纯任务框架：任务定义、调度、执行、领取、退避、幂等（只依赖标准库 + Store 接口）
internal/app/        worker_store.go（用 a.DB 实现 worker.Store）
                     worker_tasks.go（全部任务登记，单点）
                     worker_adapter.go（把任务闭包绑定到 App 方法）
                     现有业务方法（maybe* / Sweep* / 对账 / 过期 / 清理）保留不动
internal/settings/   动态配置 schema 注册表与校验（不 import httpsrv）
internal/httpsrv/    adminregistry.go（域模块注册）
                     adminmodules_*.go（按域登记路由与元数据）
                     adminconfig.go / adminaudit.go / adminworker.go（新接口）
```

- 依赖方向：`httpsrv -> app -> worker`、`app -> settings`；`worker` 不 import `app`/`httpsrv`/`mydb`，`Store` 由 `app` 注入，避免循环依赖。
- 原 `*Scheduler` 上的 `maybe*` 方法改为 `*App` 方法（或保留薄包装），业务逻辑不变。

### 4.2 任务模型与接口

```go
// internal/worker/task.go
type Result struct {
    Summary string          // 人类可读摘要，写 result_json
    Data    json.RawMessage // 结构化结果，大小上限 64KB
}

type Func func(ctx context.Context, payload json.RawMessage) (Result, error)

type Registration struct {
    Code        string        // 全局唯一，snake_case，如 "purge_expired_logs"
    Name        string        // 中文显示名
    Group       string        // "orders" / "cleanup" / "billing" / "health" / "alert" / "system"
    Schedule    string        // "@every 30s" 或 5 段 cron；空表示仅手动触发
    Timezone    string        // 空 = 系统时区
    Timeout     time.Duration // 单次执行上限
    MaxAttempts int           // 默认 3
    Backoff     time.Duration // 默认 30s，指数退避基准
    MaxBackoff  time.Duration // 默认 30m
    Concurrency int           // 同 job 最大并发，默认 1
    Dedupe      DedupeMode    // DedupeSlot（默认）/ DedupeDay / DedupeNone
    Overlap     OverlapPolicy // OverlapSkip（默认，有未完成 run 则跳过本槽）/ OverlapQueue
    Func        Func
}

type Store interface {
    SyncJobs(ctx context.Context, defs []JobDef) error
    DueJobs(ctx context.Context, now time.Time, limit int) ([]JobDef, error)
    EnqueueSlot(ctx context.Context, jobCode string, nextRun time.Time) (int64, bool, error)
    Claim(ctx context.Context, runnerID string, now time.Time, limit int) ([]Run, error)
    Renew(ctx context.Context, runID int64, runnerID string, until time.Time) (bool, error)
    Reap(ctx context.Context, now time.Time) (int, error)
    Finish(ctx context.Context, runID int64, runnerID string, outcome Outcome) error
    ReleaseOnShutdown(ctx context.Context, runID int64, runnerID string) error
    // 手动操作
    ManualEnqueue(ctx context.Context, jobCode, requestID, admin string) (int64, error)
    RetryDead(ctx context.Context, runID int64, requestID, admin string) (int64, error)
}
```

### 4.3 持久化表结构（新增迁移）

`worker_jobs`（任务定义与下个触发时间）：

| 列 | 类型 | 说明 |
|---|---|---|
| `code` | varchar(64) PK | 任务编码，与代码注册表一致 |
| `name` / `group_name` | varchar | 展示名与分组 |
| `schedule` | varchar(64) | 调度表达式（启动时由代码注册表 upsert，管理端只能改启停与参数，不允许改 `code`） |
| `timezone` | varchar(64) | 空=系统时区 |
| `timeout_sec` / `max_attempts` / `backoff_sec` / `max_backoff_sec` | int | 执行策略；注册表默认值，管理端可在上限内覆盖 |
| `concurrency` | int | 同 job 并发上限 |
| `dedupe_mode` / `overlap_policy` | varchar(16) | 幂等与重叠策略 |
| `enabled` | tinyint | 管理端启停 |
| `next_run_at` | datetime | 下次触发时间 |
| `last_run_at` | datetime | 最近入队时间 |
| `updated_at` | timestamp | 更新时间 |

`worker_runs`（执行记录，兼作死信）：

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | bigint PK | 运行 ID |
| `job_code` | varchar(64) | 任务编码 |
| `dedupe_key` | varchar(191) | 幂等键：调度槽 `<code>:slot:<unix秒>` / 按日 `<code>:day:<YYYY-MM-DD>` / 手动 `manual:<uuid>` |
| `trigger_type` | varchar(16) | `schedule` / `manual` / `retry` |
| `retry_of` | bigint NULL | 手动重跑/死信重试的来源 run |
| `request_id` | varchar(64) | 手动触发的管理端 Request ID |
| `status` | varchar(16) | `pending` / `running` / `succeeded` / `failed` / `dead` / `canceled` |
| `attempt` / `max_attempts` | int | 当前尝试次数（领取时 +1） |
| `scheduled_at` / `started_at` / `finished_at` | datetime | 时间线 |
| `lease_owner` / `lease_until` | varchar / datetime | 执行者标识与租约 |
| `reclaim_count` | int | 租约过期被回收次数，防无限重排 |
| `duration_ms` | int | 最近一次执行耗时 |
| `error_code` / `error_summary` | varchar | 失败原因（截断 512 字符，脱敏） |
| `result_json` | json | 结果摘要，≤64KB |

约束与索引：`UNIQUE(job_code, dedupe_key)`；`KEY(status, scheduled_at)`；`KEY(job_code, status)`；`KEY(status, lease_until)`。

### 4.4 调度/领取/重试/回收算法

1. **登记**：启动时 `SyncJobs` 将代码注册表 upsert 到 `worker_jobs`（新增插入；已有只更新 `name/schedule/timeout` 等定义列，保留管理端的 `enabled` 与 `next_run_at`；`next_run_at` 为空则填首次触发）。
2. **触发（materialize）**：每个 job 在事务内 `SELECT ... FROM worker_jobs WHERE code=? FOR UPDATE`；若 `enabled=1 AND next_run_at<=NOW()`：计算本次槽位 `dedupe_key`（重算 `next_run_at` 推进到下一个触发点），检查未完成 run：
   - `OverlapSkip` 且存在 `pending/running` → 只推进 `next_run_at`，不建 run；
   - 否则 `INSERT ... ON DUPLICATE KEY UPDATE id=id` 建 `pending` run；推进 `next_run_at`。
   - 行锁使多实例只有一个能推进同一槽位；唯一键兜底重复。
3. **领取（claim）**：事务内锁 `worker_jobs` 行，统计该 job `status='running'` 数 < `concurrency`，取 `pending AND scheduled_at<=NOW()` 最早一条；`UPDATE ... SET status='running', lease_owner=?, lease_until=NOW()+INTERVAL (timeout+30)s, started_at=NOW(), attempt=attempt+1 WHERE id=? AND status='pending'`；提交后交 goroutine 池执行（全局并发 `worker_max_parallel`，默认 8；heavy 不由 ticker 串行阻塞）。
4. **续租**：超过 `timeout/3` 的执行由 Runner 定时 `UPDATE worker_runs SET lease_until=... WHERE id=? AND lease_owner=?`；续租失败（租约已被回收）取消本地 context。
5. **回收**：`Reap` 扫描 `status='running' AND lease_until<NOW()`：未超过 `max_attempts` 且 `reclaim_count<max_attempts` → 置 `pending`、清租约、`reclaim_count+1`、`scheduled_at=NOW()`；否则 `dead`，`error_code='lease_expired'`，触发死信告警。任务必须可重入（至少一次执行语义）。
6. **完成**：仅当 `lease_owner` 仍等于执行者才更新；成功 `succeeded`；错误且 `attempt<max_attempts` → `pending` + `scheduled_at=NOW()+backoff(attempt)`；否则 `dead`。`backoff = min(max_backoff, base * 2^(attempt-1))`，叠加 ±20% 抖动。
7. **关闭**：不再领取；等待在途 run 至 `worker_drain_timeout`（默认 15s）；未完成且租约仍属于本进程的 run 置回 `pending`、清租约、`attempt-1`（不计失败），保证重启后续跑；超时未返回的由租约回收兜底。

### 4.5 任务登记表（现有任务迁移，保留原间隔）

| 旧任务 | 新 job code | 调度 | 超时 | 并发 | 说明 |
|---|---|---|---|---|---|
| `pay_expire` | `pay_expire` | `@every 30s` | 30s | 1 | 订单池语义保留：钱相关任务独立，不被 heavy 阻塞 |
| `deliver_recover` | `deliver_recover` | `@every 30s` | 60s | 1 | 复用 `claimDeliver` 等幂等保护 |
| `purge_pay_orders` | `purge_pay_orders` | `@every 30s` | 120s | 1 | 只删未支付 |
| `retry_content_invalidate` | `retry_content_invalidate` | `@every 60s` | 30s | 1 | |
| `flush_usage` | `flush_usage` | `@every 60s` | 60s | 1 | |
| `part_exhaust_sync` | `part_exhaust_sync` | `@every 60s` | 60s | 1 | |
| `purge_rate_counters` | `purge_rate_counters` | `@every 60s` | 60s | 1 | |
| `sweep_pending_logs` | `sweep_pending_logs` | `@every 60s` | 60s | 1 | |
| `purge_expired_logs` | `purge_expired_logs` | `@every 1h`（按原日级保留期内部判定） | 30m | 1 | 大表删除，独立超时 |
| `purge_moderation` | `purge_moderation` | `@every 1h` | 30m | 1 | |
| `mihomo` | `mihomo_keepalive` | `@every 60s` | 30s | 1 | |
| `relay_cron` | `relay_account_cron` | `@every 60s` | 300s | 1 | 原 flock 由单例槽位 + 幂等取代 |
| `refresh_workbuddy` | `workbuddy_refresh` | `@every 60s` | 120s | 1 | |
| `coding_ref` | `coding_ref_fetch` | `@every 1h` + `DedupeDay` | 300s | 1 | 原日期标记文件由按日幂等键取代 |
| `probe_fields` | `probe_fields` | `@every 60s` | 120s | 1 | |
| `probe_input_budget` | `probe_input_budget` | `@every 60s` | 300s | 1 | |
| `calibrate_ratio` | `calibrate_ratio` | `@every 60s` | 60s | 1 | |
| `free_daily` | `free_daily` | `@every 60s` | 60s | 1 | |

新增任务（包装现有实现或阶段已交付函数）：

| job code | 调度 | 说明 |
|---|---|---|
| `health_check` | `@every 60s` | 上游/账号健康检查与冷却恢复（阶段 3/4 函数） |
| `provider_status` | `@every 5m` | 供应商状态检查 |
| `model_capability_refresh` | `@every 6h` | 模型能力刷新（阶段 3 注册中心） |
| `stats_rollup` / `stats_verify` | `0 * * * *` / `30 2 * * *` | 统计汇总与定期校验 |
| `reconcile_billing` | `10 3 * * *` | 账单对账（阶段 6 对账实现） |
| `plan_expire` | `@every 5m` | 套餐/权益/额度包过期与暂停 |
| `quota_reset` | `0 0 * * *` | 用户额度重置 |
| `refund_process` | `@every 60s` | 退款异步处理（若阶段 6 为异步） |
| `alert_dispatch` | `@every 30s` | 告警发送与重试 |
| `config_sync` | `@every 60s` | 配置版本刷新（阶段 10 用版本轮询） |
| `cache_refresh` | `@every 5m` | 缓存预热/刷新 |
| `data_integrity_check` | `10 4 * * *` | 定期数据校验 |

> 迁移约束：`relay_account_cron`、`coding_ref_fetch` 移除前先确认服务器上没有外部 crontab/systemd/system 仍调用旧锁文件或脚本；确认后删除 `scheduler_relay.go` 的锁文件与日期标记，不留双轨。

### 4.6 管理后台模块注册（S9.12）

在现有 `adminRoute`（`h`/`ro`/`pub`）上扩展元数据，由域模块登记表派生唯一 `adminHandlers`：

```go
type adminRoute struct {
    h   adminRouteHandler
    ro  bool
    pub bool
    // 新增元数据
    module     string   // 业务域：users/keys/sources/pricing/orders/billing/content/logs/providers/system/worker
    permission string   // 阶段 7 RBAC 权限键，如 "users.write"；空=沿用管理员登录态
    audit      string   // 审计动作分类：""（只读不审计）/"config.change"/"user.ban"/"key.create"/"worker.run" 等
    sensitive  bool     // 处理敏感数据（密钥明文、凭据），审计与日志强制脱敏
}

type AdminModule struct {
    Name        string
    Title       string
    MenuOrder   int
    Routes      map[string]adminRoute
    Register    func() // 域初始化（可选）
}
```

- 拆分：`adminapi_handlers.go` 三个大 map 按域拆分到 `adminmodules_*.go`，每个域一个文件，`init()` 调用 `registerAdminModule`；`adminHandlers` 为合并后的只读快照（`adminRows()`/`adminHandlers` 派生），启动期校验：重复路由 panic、路由名为空 panic、无 handler panic。
- 菜单：`adminmenu.go` 改为从注册表 + 权限生成（只输出当前管理员可见项），不再手工维护第二份路由清单。
- 兼容性：246 条路由的 `route` 名、`ro`、`pub` 必须与重构前完全一致（前端不改调用名）。用重构前快照做金标准测试。
- 负责人：路由名与旧文件一一对应，避免同域多人并行改同一文件；由主代理分配域模块。

### 4.7 统一配置管理（S9.13）

```go
// internal/settings/spec.go
type Kind string // "int" | "bool" | "string" | "enum" | "duration" | "json"
type Spec struct {
    Key         string   // 与 settings 表 key 一致
    Group       string   // 分组：core/routing/billing/security/worker/relay/...
    Title       string
    Kind        Kind
    Default     string   // 缺省值（字符串形式，按 Kind 解析）
    Min, Max    *int64   // int/duration 范围
    Enum        []string
    Secret      bool     // 敏感值：管理端回显脱敏、审计不记录值
    HotReload   bool     // 修改后是否通知缓存版本失效
    Description string
}

func Register(Spec)              // 重复 key panic
func Get(key string) (Spec, bool)
func Validate(s Spec, raw string) (string, error)
func All() []Spec
```

- `settings` 表继续作为存储（KV），不新建表；新增/改造读写入口 `app.SettingGetSpec/SettingSetSpec`，写入先校验后落库并 bump `settings.version`（阶段 10 用于跨实例同步）。
- 历史键迁移：梳理管理端所有可写键 + 代码读取键，全部登记为 `Spec`；读取未登记键：返回原值并记录一次告警日志（兼容期内不报错）；写入未登记键：拒绝（管理端统一走 `config_set`）。
- 管理端接口：`config_schema`（只读，返回分组 + 脱敏后的 Spec 与当前值）、`config_set`（校验 + 落库 + 审计 + 版本 bump）。原 `*_settings/*_set` 接口保留到迁移完成，其内部改为调用同一封装；删除前端硬编码选项，改读 `config_schema` 的 `Enum`。迁移完成后删除重复的旧接口（不并存两套配置源）。
- 缓存：配置读取走 L1 TTL 缓存 + 版本失效；worker 的 `config_sync` 任务每 60s 刷新版本（阶段 10 增强为跨实例即时失效）。

### 4.8 操作审计（S9.14）

新增表 `admin_audit_logs`（迁移 `migrate_admin_audit.go`）：

| 列 | 说明 |
|---|---|
| `id` | bigint PK |
| `admin_id` / `admin_name` | 操作者（登录态取得，禁止信任请求体） |
| `route` / `method` | 管理端 route 与 HTTP 方法 |
| `action` | 审计分类（来自路由元数据 `audit`） |
| `target_type` / `target_id` | 操作对象（从 handler 显式传入的 `AuditTarget`，不解析自由文本） |
| `request_id` | 链路 ID |
| `ip` / `user_agent` | 来源（截断） |
| `result` | `ok` / `denied` / `error` |
| `summary` | 脱敏后的变更摘要（如字段名 + 旧值/新值；`Secret` 字段写 `***`；禁止写密钥明文、密码明文、完整凭据） |
| `created_at` | 时间；索引 `(admin_id, created_at)`、`(target_type, target_id)` |

- 写入口：`httpsrv` 审计包装函数 `auditWrite(r, sess, meta, target, result, summary)`；只读路由不写审计（除非敏感查询，如导出密钥明文，由元数据 `sensitive=true` 强制记录）。
- 落库策略：普通写操作同步插入（2s 超时），失败记录错误并转交 `audit_retry` 补偿队列（复用 `worker_runs`，任务类型 `audit_retry` 或独立表）；`config.change`、权限/资金类路由插入失败则请求失败（fail-closed）。
- 保留期：`admin_audit_logs` 永久保留（与 `balance_audit_logs` 同口径）；导出功能由阶段 8/11 提供。
- 与 `balance_audit_logs` 分工：资金账本仍只记资金事件；操作审计记「谁在管理端做了什么」，不替代账本。

### 4.9 任务监控接口（S9.15）

| 路由 | 方法 | 说明 |
|---|---|---|
| `worker_jobs` | GET | 任务列表：状态、下次触发、最近执行、成功率、失败/死信数；支持 `group` 过滤 |
| `worker_job_save` | POST | 修改 `enabled`、`timeout_sec`、`max_attempts`、`concurrency`（仅允许在注册表上限内；禁止改 `code`） |
| `worker_job_toggle` | POST | 启停（等价于 `enabled` 字段） |
| `worker_runs` | GET | 执行记录分页：按 job/status/时间过滤；死信默认筛选项 |
| `worker_run_detail` | GET | 单条 run 详情（`result_json` 摘要、错误、attempt 历史） |
| `worker_run_retry` | POST | 仅 `dead`/`failed` 可重试；新 run `trigger=retry`、`retry_of=原 id`、独立 `dedupe_key` |
| `worker_run_now` | POST | 立即执行一次（`trigger=manual`）；同一 job 未完成 run 时默认拒绝（避免重复执行） |
| `worker_stats` | GET | 按 job 聚合：近 24h 执行数/成功率/平均耗时/死信数 |

- 权限：阶段 7 RBAC 权限键 `worker.read` / `worker.operate`；未启用 RBAC 时仅管理员登录 + CSRF。
- 审计：`worker_job_save`、`worker_job_toggle`、`worker_run_retry`、`worker_run_now` 均必须写 `admin_audit_logs`。
- 手动执行限制：写操作进入频率限制（每分钟 N 次，按管理员），防止误点放大；拒绝执行运行中/未完成的任务；`enabled=0` 的任务允许手动执行一次（需审计），但不会恢复调度。

---

## 5. 流程改造点与现有代码边界

| 现有位置 | 改造 | 边界/说明 |
|---|---|---|
| `cmd/aiapigo/main.go:121-122` | 用 `worker.Runner` 替代 `app.NewScheduler/Start` | 仅在 API+Worker 同进程模式启动；阶段 10 拆出独立 Worker 模式 |
| `cmd/aiapigo/main.go:164` | 优雅退出改为 `runner.Stop(ctx)`，随后关账队列/DB/Redis | 保留现有顺序：先停监听，再 drain 队列 |
| `internal/app/scheduler.go`、`scheduler_pool.go` | 删除两池循环与注册表 | 任务定义迁入 `worker_tasks.go` |
| `internal/app/scheduler_relay.go` | 删除 flock 与日期标记；改为任务幂等 | 迁移前核对服务器 crontab/systemd，无外部调用方 |
| `scheduler_usage.go`、`scheduler_content.go`、`scheduler_tasks.go` | `maybe*` 改为 `*App` 方法或普通函数 | 业务逻辑不重写，仅去 `Scheduler` 接收者 |
| `internal/httpsrv/adminapi.go` | 分发改读派生后的注册表；插入审计包装与 RBAC 校验点（阶段 7 接口） | 保持 404/401 形状与 `selfUseShrink` 行为不变 |
| `internal/httpsrv/adminapi_handlers.go` | 按域拆分到 `adminmodules_*.go`；删除 `Part2/Part3` | 路由快照测试保证等价 |
| `internal/httpsrv/server.go:47-49` | 删除「≥100 panic」兜底，改为启动期注册表自检 + 测试 | 防分表丢失的目的由单点注册与测试接管 |
| `adminmenu.go` | 菜单由模块元数据生成 | 与前端约定的 menu key 不变 |
| `adminsettings*.go`、`admincoresettings.go` | 逐步改为 `config_schema/config_set` | 旧接口迁移完成后删除 |
| `settings` 表 | 不新建表，增加版本号 key（`settings.version`） | 阶段 10 用于跨实例失效 |
| `auditlog.go`、`adminauditlogs.go` | 资金账本保持；新增操作审计表与查询页 | 两套审计不混用 |

---

## 6. 测试清单与验收标准

### 6.1 单元测试（新增）

| 测试文件 | 覆盖 |
|---|---|
| `internal/worker/registry_test.go` | 重复 code panic、schedule 解析、默认值 |
| `internal/worker/schedule_test.go` | 槽位推进（cron/interval/时区）、按日 dedupe key |
| `internal/worker/backoff_test.go` | 指数退避上限、抖动范围、attempt 边界 |
| `internal/worker/runner_test.go` | 取消、超时、panic 恢复、全局并发、关闭时在途任务释放 |
| `internal/worker/breaker?`（无） | 不属于本阶段 |
| `internal/app/worker_store_test.go` | 领取并发、租约续期、过期回收、重排上限、重复入队 |
| `internal/app/worker_tasks_test.go` | 每类任务包装后的幂等性：重复执行不产生二次退款/二次扣费/重复告警 |
| `internal/settings/registry_test.go` | 类型校验、范围、enum、默认值、重复登记 |
| `internal/httpsrv/adminroutes_test.go` | 旧路由快照等价、元数据完整性（写路由必须有 audit）、无重复 |
| `internal/httpsrv/adminaudit_test.go` | 审计写入、脱敏、敏感字段不泄露、fail-closed 分类 |

### 6.2 集成测试（MySQL 测试库；无库环境自动跳过）

| 场景 | 期望 |
|---|---|
| 任务重启恢复 | 入队 pending 后停进程，重启后 run 被执行且仅执行一次（按 dedupe） |
| 双 Runner 并发 | 同一槽位只生成 1 个 run；同一 job 同时执行数 ≤ `concurrency` |
| Worker 崩溃恢复 | 执行中 kill，租约过期后被另一 Runner 回收并重跑；重跑次数上限后转 `dead` 并生成告警 |
| 重试与死信 | 连续失败达到 `max_attempts` 后 `dead`，`error_summary` 有脱敏原因；手动重试生成新 run |
| 手动立即执行 | 生成 `trigger=manual` run，`request_id`/管理员写入审计；并发点击只接受一次（未完成拒绝） |
| 超时取消 | 长任务到 `timeout_sec` 被取消并释放并发槽位 |
| 订单任务不被阻塞 | heavy 任务执行 30s 时，`pay_expire` 仍按 30s 正常执行 |
| 配置校验与热加载 | 非法配置被拒绝且旧值不变；合法修改后 60s 内各读取方看到新值（单实例） |
| 审计覆盖 | 遍历注册表所有非只读路由，调用后均产生审计记录（测试桩） |

### 6.3 回归验证

- 现有 110 个测试全绿：`go test ./...`。
- 任务行为对照：对每项迁移任务，用旧实现与新实现跑同一输入（固定时间、mock 上游/DB），输出一致。
- 管理端路由对照：重构前后 246 条路由的 `route/ro/pub` 集合完全一致；菜单可见项一致。
- `bash ~/.dsh/skills/code-review/scripts/check-code-gate.sh <项目根> --changed-only` 与 `pre-commit-check.sh` 通过。

### 6.4 验收清单（阶段完成）

- [x] 原 Scheduler 的任务均由 Worker 注册和调度，旧双池计时循环已移除。
- [x] 进程重启、Worker 崩溃、租约过期三种情况均有自动化测试覆盖且通过。
- [x] 任务表/重试/死信/手动重跑可用，管理端任务页可查询与操作，操作有审计。
- [x] 基线 302 条管理路由已迁移，名称、只读与公开属性均通过快照核对。
- [ ] 配置 schema 覆盖全部管理端可写键，非法输入拒绝，敏感配置不回显。
- [x] 写路由与敏感读路由共 182 项，在替换业务回调后逐条经过审计封装，验证真实写库。
- [ ] `go test ./...` 全绿；新增测试全部运行并记录命令与结果。

---

## 7. 风险与回滚

| 风险 | 影响 | 缓解 |
|---|---|---|
| 任务至少一次语义导致重复副作用 | 重复签到、重复扣费、重复退款 | 每类任务必须复用既有业务幂等键（如 `pay_deliver_records` 唯一、订单状态 CAS、扣费幂等键）；任务登记表逐项标注幂等依据并由测试覆盖 |
| 调度间隔/时间点变化导致行为漂移 | 清理延迟、签到时间变化 | 保留原间隔；例外项（日志清理、coding_ref）在文档与测试中显式列出并评审 |
| 双 Runner 竞态或时钟偏差 | 重复执行/漏执行 | 以数据库时间 `NOW()` 为准；事务行锁推进 `next_run_at`；唯一键兜底；集成测试用双 Runner 验证 |
| 订单池任务被新框架延迟 | 关单/补发货延迟，影响资金 | 订单类任务独立 `group=orders`、`@every 30s`、并发 1；压测 heavy 并发下的调度抖动（目标 <5s） |
| 路由拆分遗漏/重复 | 管理端 404 或行为变化 | 快照测试（从重构前代码导出 246 路由清单）作为合并门禁；主代理按域拆分并逐域验收 |
| 审计写入失败影响业务 | 管理端不可用 | 分级：资金/权限/配置 fail-closed，其余异步补偿；补偿队列上限与死信告警 |
| 迁移表结构 | 旧库升级失败 | 迁移只新增表/索引，幂等；先备份再升级；回滚仅需回退二进制（新表保留不影响旧版本） |
| 外部进程仍使用锁文件 | 重复签到/积分 | 迁移前审计服务器 crontab/systemd/进程；确认无调用后删除锁文件逻辑 |

**回滚方法**：本阶段数据库变更全为新增（`worker_jobs`、`worker_runs`、`admin_audit_logs`、`settings.version` 键），无破坏性 DDL。出现严重问题时回退到上一版本二进制（旧 ticker 逻辑仍在上一版本中），保留新表即可；新表数据不影响旧版本运行。灰度期间可用配置开关 `worker.mode=legacy|db`（仅过渡用，阶段封版前删除）控制启用，但不作为长期双轨。

---

## 8. 预计改动文件清单

**新增**
- `internal/worker/task.go`、`registry.go`、`runner.go`、`store.go`、`schedule.go`、`backoff.go`、`lease.go`、`*_test.go`
- `internal/app/worker_store.go`、`worker_tasks.go`、`worker_adapter.go`、`worker_store_test.go`、`worker_tasks_test.go`
- `internal/app/migrate_worker.go`、`migrate_admin_audit.go`
- `internal/settings/spec.go`、`registry.go`、`registry_test.go`
- `internal/httpsrv/adminregistry.go`、`adminmodules_<domain>.go`（约 10~14 个域文件）、`adminconfig.go`、`adminaudit.go`、`adminworker.go`、对应测试
- `docs/plan/phases/p9-worker-admin.md`（本文档）、`docs/runbooks/worker.md`（运维手册，故障与手工重跑）

**修改**
- `cmd/aiapigo/main.go`（Runner 启停）
- `internal/app/scheduler.go`（删除或仅保留类型迁移过渡）、`scheduler_pool.go`、`scheduler_relay.go`
- `internal/app/scheduler_usage.go`、`scheduler_content.go`、`scheduler_tasks.go`（去 `Scheduler` 接收者）
- `internal/httpsrv/adminapi.go`、`adminapi_handlers.go`、`adminmenu.go`、`server.go`
- `internal/httpsrv/adminsettings*.go`、`admincoresettings.go`（迁移到统一配置封装）
- `internal/app/settings.go`（版本与新读写封装；以实际实现文件为准）
- `internal/app/auditlog.go`（不动资金账本语义，仅补操作审计接线）

**删除**
- `internal/app/scheduler_pool.go` 两池循环与 `adminapi_handlers.go` 的 `Part2/Part3` 手工分表
- `scheduler_relay.go` 的本地文件锁与日期标记（确认无外部调用后）
- 旧的分散设置读写接口（迁移完成后，避免两套配置源并存）

---

## 9. 完成定义（DoD）

1. Worker 任务中心替代原 `Scheduler`：所有周期任务在 `worker_tasks.go` 单点登记，任意实例上每个槽位最多执行一次（业务幂等兜底），重启/崩溃不丢任务。
2. `worker_jobs` / `worker_runs` 持久化、重试、退避、死信、手动重跑、任务监控页与审计均可用。
3. 管理端 246 路由由域模块注册表派生，无生产行为变化；菜单/权限/审计元数据单一来源。
4. 配置 schema 单点注册与校验，敏感值不回显；操作审计写路由全覆盖。
5. `go test ./...` 全绿，新增测试与集成测试全部运行通过，命令与结果写入提交说明；阶段验收清单逐项勾选并由主代理评审。
6. 旧 ticker、本地文件锁、三张手工路由表已删除，不存在新旧两套任务/路由机制。

## 10. 实施记录

2026-12-26，以 `0f8b62e9` 为准。旧计划中的任务和路由数量早于阶段 8。发布及回滚以[运维手册](../../runbooks/worker.md)为准，设计取舍见 [ADR 0009](../../adr/0009-worker-admin.md)。

### 10.1 调度与后台

`internal/app/worker_tasks.go` 登记 37 项任务。订单组三项每 30 秒运行。`mihomo`、`relay_cron`、`refresh_workbuddy` 和 `coding_ref` 分别改名为 `mihomo_keepalive`、`relay_account_cron`、`workbuddy_refresh`、`coding_ref_fetch`。模型目录更新每小时检查，按日去重。日志清理按小时调度。`billing_v2_worker` 恢复预扣，`reconcile_billing` 单独执行每日对账。阶段 8 的指标、告警评估和归档保留原开关。任务死信与校验差异写入站内告警。

迁移 `2026122603` 新建 `worker_jobs`、`worker_runs`、`worker_attempts`，复用已有管理审计表。未提供双轨开关。快照涵盖 300 条原路由及 2 条菜单路由，新增 8 条 Worker 和 3 条配置接口。页面均相对当前管理目录。

| 模块 | 管理入口与覆盖范围 |
|---|---|
| 用户、密钥 | `users.html`、`keys.html` |
| 渠道、账号、模型 | `sources.html`、`proxy.html`、`models.html` |
| 调度、会话 | `dispatch_settings`、`session_settings` 等接口，沿用原设置入口 |
| 计费、套餐 | `prices.html`、`orders.html`、`products.html`，独立账本管理页待补 |
| 日志、监控 | `logs.html`、`dashboard.html`、`worker.html` 的指标与告警 |
| 配置、安全 | `settings.html`、`moderation.html` 及 `worker.html` 的配置与审计 |
| Worker | `worker.html` 的任务、运行记录和手动操作 |
| 插件 | 待阶段 11 |

### 10.2 首轮验证和余项（2865a0f5）

- Windows 运行 `go test ./... -count=1 -p 4 -json`，含子测试通过 995 项、跳过 132 项。`go vet ./...` 通过。另在 MariaDB 11.4.5 空测试库通过 `go test ./internal/app -run '^TestWorkerDB$' -count=1 -v`，覆盖双 Runner、过期租约、旧凭证拒写、重试与死信、重跑、告警去重、套餐在途预扣保护和配置版本刷新。
- Linux amd64、CGO 关闭，`go build ./internal/...`、`go vet ./internal/...` 和主程序交叉编译通过。Git Bash 检查 `run.sh` 语法和 `scripts/check-modules.sh` 通过。Windows 空目录验证安装页和健康检查。Edge 使用模拟接口验证桌面与窄屏的手动执行、重试及 CSRF。
- 未完成 Linux 进程强杀、真实站点端到端验证及重负载下订单抖动测试。发布前必须排查外部 relay 与 coding-ref 作业，核对站点属主及权限。当前环境没有服务器结构门禁和知识库工具。
- 旧同步回调中仅写日志的错误无法触发重试，取消依赖回调配合。复杂配置仍用专用编辑器，尚未验证所有旧键。审计已检查写路由元数据，逐接口写库回归与普通审计失败后的持久补偿仍待完成。现有菜单保留原页面布局，按权限展示新增入口。

### 10.3 Linux 复验和补偿

- Alpine x86_64 快照使用 MariaDB 11.8.10 与 Redis 8.8.1。运行 `TestWorkerDB`、`TestAdminWriteAuditDB`，双 Runner、死信、过期凭证、重放和 182 项写入及敏感读审计检查通过。业务回调由桩替换，逐项校验数据库结果。
- 专用空库 `kill_worker_test` 可用 `go test -c -o app.test ./internal/app` 和 `bash scripts/test-worker-crash.sh` 重现进程强杀。不得使用站点库。
- 补偿队列满或批次写入失败后暂存到每实例独立的 `runtime/audit-pending`。文件 0600，上限 1024 个，每秒回放最多 8 个。监控目录积压和日志，按请求号核对重复写入。内存队列在落盘前异常退出仍可能丢失。
- 修正两个依赖机器日期和时区的测试。`go test ./... -count=1 -p 4` 通过 997 项、跳过 133 项。Linux QEMU 上的性能阈值需在目标硬件复核。专用设置编辑器继续校验跨字段约束，静态扫描覆盖后台直接写入的字面键，动态组合和生产外部计划任务仍需核对。
