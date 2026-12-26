# ADR 0006: 阶段 6 计费、账本与 TokenPlan 关键决策

- 状态：已接受
- 日期：2026-12-26
- 关联：[p6 文档](../plan/phases/p6-billing-tokenplan.md)、[进度看板](../plan/progress.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)

## 背景

阶段 0 审计确认的计费问题：金额一律 `float64` 元（`users.balance` decimal、`balance_logs.amount` decimal），余额扣减是「先 SELECT、在 Go 里减、再 UPDATE」，并发下会互相覆盖；`billingApply` 与额度包、赠送批次、余额三套账混在一起；扣费失败无幂等键，重复回调/重试可能重复扣款；无价格版本，管理员改价会改写历史账单口径；请求终态（上游失败、客户端断开、超时、无 usage）的计费规则散落在各处；进程崩溃后预扣可能遗留；没有对账与异常记录；TokenPlan 只有旧的 `grantbatch`（金额批次），无套餐实体与逐笔消费明细。

阶段 6 的目标（p6）是：金额改整数 µ 元账本，预扣 → 结算 → 释放/冲正全链路幂等，终态规则显式化，崩溃后可恢复，每日对账落异常，套餐域与旧批次迁移，且能用 `billing_v2` 开关随时回退旧路径。

## 决策

1. **金额用整数 µ 元（`internal/app/money`）**：1 元 = 1,000,000 µ，账本/预扣/分录/费率全部 `int64`；汇率用「µ 元/百万 token」；乘法走 `money.MulDiv`（`big.Int` 中间量 + 四舍五入），不接受 float 进入财务路径。float 只留在旧接口签名与展示边界（`yuanMicro` / `microYuanFloat`）。`users.balance` 不改型，由账本同步（`syncUserBalanceFromLedger`）维持旧读路径。
2. **账本不可变（`ledger_entries`）**：只增不改不删；冲正写反向分录（`Reverse`），不改原分录；`idempotency_key` 唯一约束是防重扣的最后一道闸。余额恒等式：`available_u == SUM(amount_u)`、`available_u + frozen_u == SUM(amount_u + frozen_delta_u)`。
3. **价格版本与快照（`price_versions` / `price_rules_v2` / `price_snapshots`）**：版本状态 `draft/active/retired`；规则按源+模型+池+时段匹配；预扣时写一份快照（规则整份 + 系数 + 分项金额，`request_id` 唯一），结算只认该快照，改价只影响新请求。快照写入后无修改路径。
4. **预扣/结算/释放/冲正（`holds`）**：`PreHold` 用条件 UPDATE（`available_u >= amount`）原子冻结，影响 0 行即余额不足；`Settle` 幂等（`idempotency_key='settle:'+reqID`），实际 ≤ 预扣退差额、实际 > 预扣按策略补扣（`billing_enforce` 开则拒、关则允许补扣/透支）；`Release` 全额退冻结；`Reverse` 写反向分录。四个动作的幂等键分别是 `hold:` / `settle:` / `release:` / `reversal:<entryID>`。
5. **终态规则显式化（`billingv2.DecideTerminal` 纯函数）**：上游失败且无输出 → `Release`；未产生输出且非正常完成（客户端断开/超时/上游中断）→ `Release`；其余 `Settle`：完整 usage 用真实值，部分 usage 用已有字段并把缺项按估算补上（`estimated_fields`），无 usage 按估算计费并标 `no_usage` + 异常候选；免费模型仍 `Settle` 金额 0 以保留消耗记录。结算失败（写库失败）hold 保持 `active`，由 Worker 补偿，不阻塞响应。
6. **崩溃恢复（`billingv2.RecoverExpired`）**：Worker 每分钟扫「已过期 active hold」（`expires_at` 与 `lease_until` 都过期），查 `request_logs` 终态观测：有日志/usage → 结算（含估算标记）；无 → 释放；未过期不动；单笔失败不吞。
7. **对账与异常（`billingv2.Store.Reconcile`）**：每日一次（`billing_v2_reconcile_day` 记日期，失败不写标记以便重试）；检测账户 `available_u+frozen_u` vs 账本净额、过期仍 active 的 hold、成功无结算、有结算无请求、快照缺失、TokenPlan 额度核对；差异落 `finance_anomalies`，修复走 `FixAnomaly`（必须带 resolution 说明，且只走调整/冲正分录，不直接改余额）。
8. **TokenPlan 域（`internal/app/tokenplan`）**：四级资源池（`basic/intermediate/advanced/top`）由 `resource_pools` 字典承载；套餐是「额度与有效期」实体（`token_plans` / `token_plan_purchases` / `token_plan_consumptions` 逐笔明细 / `token_plan_reservations` / `token_plan_refunds`），价格与套餐权益分离。消费走 `tokenplan.Service`，带幂等与并发额度控制。
9. **`billing_v2` 开关与回滚**：`billing_v2` 默认 `"0"`（审批为 bool 注册项）。关闭时 `BillingCharge` 走旧实现（`billingChargeLegacy`，行为与阶段 5 一致）；开启时走新路径（`billingChargeV2`：价格快照 → 预扣 → 结算），且 `billingApply` 也切到 `ledgerApplyV2`（adjust 分录 + 双写流水 + 镜像 users.balance）。回滚就是把 `billing_v2` 改回 `"0"`，新表不删、历史账本不回滚。
10. **双写与兼容读**：入账类双写 `balance_logs`（旧表，15 天清理）与 `balance_logs_v2`（长期账本）；`billing_v2_legacy_logs` 默认 1（可关旧表写）。读来源 `BalanceLogsReadSource` / `ReadBalanceLogsSource` 在 v2 开启且表存在时切到 `balance_logs_v2`，否则回退旧表；`httpsrv` 的余额流水/消费统计有 v2 适配。
11. **旧批次退役（`grantbatch`）**：`user_grant_batches` 剩余额度一次性转成账本 `adjust` 分录（幂等键 `adjust:grantbatch:<userID>:<batchID>`），已用完/已过期的批次跳过；迁移后旧表只读保留。`grantbatch_legacy_consume`（默认 `"1"`）迁移后置 `"0"`，关闭旧批次扣减/新增；回滚把它改回 `"1"` 即可恢复旧入口。迁移由 `(*App).MigrateGrantBatchToTokenPlan()` 执行，挂载在 `RunMigrations` 的两个分支（结构已最新提前返回分支 + 全量分支末尾），失败只记日志。
12. **迁移只增不改**：新增 9 张表（`money_accounts`/`ledger_entries`/`holds`/`price_versions`/`price_rules_v2`/`price_snapshots`/`reconciliation_runs`/`finance_anomalies`/`balance_logs_v2` 由建表清单声明，价格表由 `schemaMigrationP6PriceTables` 登记）+ `request_logs` 12 个可空列（`price_snapshot_id`/`computed_cost_u`/`charged_u`/`billing_status`/`hold_id`/`plan_consumption_id`/`idempotency_key`/`settle_at`/`no_usage`/`estimated_fields` 等）；`currentSchemaVersion=2026122601`。回滚脚本 `scripts/rollback-p6.sql` 只改开关不删表。

## 后果

- 正向：账本可核验（余额恒等式有测试）；并发预扣原子、重复结算幂等；改价不影响历史账单；终态规则逐条可测；崩溃遗留 hold 可恢复；对账差异有落表；旧路径可一键回退；资金路径无 float。
- 代价/风险：`billing_v2` 开启前需完成影子期对账（`scripts/verify-p6.sh` 只读核对）；已产生的账本分录不回滚；旧 `balance_logs` 在双写期仍是读来源之一，两表一致性依赖双写；`billing_v2=1` 时旧 `billingApply` 也走新账本，需回归旧入账语义；`no_usage` 比例需监控。
- 后续：`scripts/verify-p6.sh --apply` 在测试库演练（迁移 → 回滚开关 → 再迁移）；`grantbatch` 过期扫描与旧表清理待评估；TokenPlan 消费与套餐购买入口的 Gateway 装配；管理端对账页面。

## 备选方案

- 继续用 float 元记账：无法精确对账、并发覆盖，未采用。
- 结算时按当前价重算：改价会改写历史账单，未采用；改为预扣时冻结快照。
- 直接在 `users.balance` 上做条件扣减：与旧代码和额度包三套账耦合，且不能表达冻结/回落，未采用。
- `billing_v2` 开启后不保留旧路径：无法灰度/回退，未采用。
- 旧批次迁移成套餐实例：需要按模型/价格换算 token，迁移前后额度无法 1:1 对上，未采用；采用金额调整分录。
- 回滚删新表：会丢失已产生账本，未采用；只改开关。

## 兼容性与回滚

- 配置级回退：`billing_v2=0`（回旧扣费路径）、`grantbatch_legacy_consume=1`（恢复旧批次入口）；两项都是热生效的 settings。
- 二进制回退：回到阶段 5 提交（新表保留，旧代码忽略）。
- 结构回退：**不删表、不改历史账本**；`scripts/rollback-p6.sql` 只把开关置回默认。需要彻底清理时另行人工评估（会丢失账本，不在本 ADR 承诺）。
- 验证：`scripts/verify-p6.sh`（默认 dry-run，`--apply` 要求 `MYSQL_DB` 以 `_test` 结尾）检查新表存在、`billing_v2` 当前值、`available_u + frozen_u` vs `SUM(amount_u) GROUP BY account_id` 差异、过期 active hold 数量、TokenPlan 额度核对；只读、不改数据、不重启进程。
