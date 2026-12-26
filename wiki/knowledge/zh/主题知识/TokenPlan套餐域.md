---
basis: 源码逐行核对（2026-12-26）
kind: business_term
name: TokenPlan 套餐域
status: pending_verification
source_files:
    - internal/app/tokenplan/consume.go
    - internal/app/tokenplan/plan.go
    - internal/app/tokenplan/simulate.go
    - internal/app/tokenplan/sqlstore.go
    - internal/app/tokenplan/store.go
    - internal/app/migrate_tokenplan.go
    - internal/app/migrate_grantbatch_to_tokenplan.go
---

## 阶段 6：TokenPlan 套餐域（`internal/app/tokenplan`）

2026-12-26 阶段 6 落地。本包只负责套餐域：资源池、套餐产品、购买实例、额度预扣/结算/退款/过期与模拟定价；**不**接请求主链路、**不**写账本（`ledger_entries` 归 `billingv2`）、**不**做旧 `grantbatch` 迁移。金额一律 µ 元（`int64`），乘法走 `money.MulDiv`/`MulPercent`；「额度」是 token 数（`int64`），`valid_days <= 0` 表示永不过期。

### 文件

- `plan.go`：包入口与类型（`Plan`、`Purchase`、`Service`、`Store` 接口、`MemoryStore` 测试实现）；资源池、套餐产品、购买实例、额度。
- `store.go`：`Store` 接口 + 内存实现 `MemoryStore`；`WithLock` 把「读-校验-写」包成原子区（内存侧按 goroutine 可重入的互斥锁）。
- `sqlstore.go`：MySQL 实现（`token_plan*` 6 张表 + `resource_pools`）；`WithLock` = `mydb` 事务 + `SELECT ... FOR UPDATE`；事务内的 Store 方法走同一 `tx`。
- `consume.go`：`Service`——购买实例、有效套餐匹配、预扣（reserve）/结算（settle）/释放（release）/退款（refund）/过期；额度守恒 `remaining = quota_tokens_total - used - reserved >= 0`；过期/退款只接受无在途预扣的实例。
- `simulate.go`：`Simulate` 纯函数模拟定价（只读）：额度能撑多少 token、平台预计上游成本、平台剩余收入（售价 − 上游成本）、高危模型亏损风险；费率以「µ 元 / 百万 token」整数传入。

### 迁移与装配

- `internal/app/migrate_tokenplan.go`：`resource_pools`、`token_plans`、`token_plan_purchases`、`token_plan_consumptions`、`token_plan_reservations`、`token_plan_refunds` 6 张表（`init()` 追加到 `schemaMigrationTables`，`IF NOT EXISTS` 幂等）。
- `internal/app/migrate_grantbatch_to_tokenplan.go`：旧 `user_grant_batches` 迁移——剩余额度一次性转成账本 `adjust` 分录（幂等键 `adjust:grantbatch:<userID>:<batchID>`），迁移后 `grantbatch_legacy_consume` 置 `"0"` 关闭旧扣减入口；挂载在 `RunMigrations` 两个分支（幂等标记 `grantbatch_tokenplan_migration_v1`）。
- `app.go` 装配：`tpStore tokenplan.Store`、`tpSvc *tokenplan.Service`（惰性，`TokenPlanStore()`/`TokenPlanService()`）。

源码：[plan.go](file://internal/app/tokenplan/plan.go)、[store.go](file://internal/app/tokenplan/store.go)、[sqlstore.go](file://internal/app/tokenplan/sqlstore.go)、[consume.go](file://internal/app/tokenplan/consume.go)、[simulate.go](file://internal/app/tokenplan/simulate.go)、[migrate_tokenplan.go](file://internal/app/migrate_tokenplan.go)、[migrate_grantbatch_to_tokenplan.go](file://internal/app/migrate_grantbatch_to_tokenplan.go)、[ADR 0006](file://docs/adr/0006-phase6-billing-v2.md)
