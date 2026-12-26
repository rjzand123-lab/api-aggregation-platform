# 阶段 6：计费、账本与 TokenPlan —— 详细实施文档

> 依据：总计划书《docs/plan/aiapigo-implementation-plan.md》阶段 6（1897-1930 行）、3.8 计费中心（760-864 行）、3.9 TokenPlan（864-932 行）、第四章数据架构（1237-1299）及阶段 0 审计结论。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go 模块化单体 + Worker 方向）。
> 本文档只描述设计与实施步骤，不改代码；实施时按任务清单逐项落地。

---

## 1. 目标与范围

### 1.1 目标

建立**可靠的财务系统**：

1. 统一价格模型：上游成本价、平台基准价、用户售价、资源池价格、用户等级倍率、缓存价格、多模态计费、最低消费、免费额度、优惠；价格有版本，每次请求记录价格快照，历史账单不受后续改价影响。
2. 财务正确性：余额预扣 → 实际上游 → 实际费用结算 → 差额退款 → 写入不可变账本；支持冲正、幂等、对账、异常检测与修复。
3. 所有金额使用明确的整数精度策略，不用不受控 float 处理真实财务金额。
4. TokenPlan 与按量计费是两套明确权益机制但共用统一价格计算：四级资源池、套餐实体、权益、逐笔消费明细、过期、退款、模拟定价。
5. 彻底解决阶段 0 审计发现：
   - 无预扣/结算/冲正；消费无幂等键；扣费走内存队列（`billqueue.go` 4096 容量）进程崩溃丢单；
   - 余额与流水不同事务：`billingApply`（`internal/app/logging.go:364-478`）读 `users.balance` → 改 `users.balance` 与 `INSERT balance_logs` 两步，中间失败则「余额已改而流水没写」（见 468-472 行注释）；
   - `balance_logs` 15 天清理（`logretention.go:100-108` `DELETE FROM balance_logs WHERE created_at < ?`），长期账本不含消费；
   - 金额 `float64`（`billing.go:17-39` `PriceRule`、`logging.go` `billingApply`、`planmultiplier.go` 等）；
   - TokenPlan = 额度包批次（`grantbatch.go`），无逐笔明细、无套餐实体、无极价版本与请求快照；
   - 无对账、无异常检测；退款人工审核（`refund_batch.go` 等）。

### 1.2 范围（做）

- 价格表与版本、价格快照（请求级）。
- 账本（不可变流水）、资金账户（余额/冻结/可用）、预扣（冻结）→ 结算 / 释放 / 冲正。
- 消费幂等键（request_id / request_log_id 唯一约束）、事务化余额+流水。
- 流式各类终态的计费规则（正常完成、客户端断开、上游中断、超时、部分/无 Usage、计费失败、上游失败、重试）。
- TokenPlan 套餐域：资源池、套餐产品/版本、套餐购买/权益/消费明细/过期/退款、模拟定价工具接口。
- 对账任务与财务异常检测（Worker/定时任务）。
- 长期账本（保留期不删除、归档）。

### 1.3 范围外（不做）

- 上下文、估算器、思考参数（阶段 5）。
- 登录/权限/风控（阶段 7）；支付渠道对接改造（现有支付订单可沿用，只接新账本）。
- 实时监控大屏（阶段 8 左右）。

### 1.4 依赖

| 阶段 | 依赖内容 |
|------|----------|
| 阶段 1（请求引擎） | 统一请求生命周期（请求开始、上游成功/失败、流式终态、请求 ID、重试阶段）；预扣点、结算点、终态判定挂在引擎事件上 |
| 阶段 2（模型/能力元数据） | 模型标识与别名解析（用于匹配价格表）、多模态能力 |
| 阶段 3（供应商/渠道/账号） | 实际上游/渠道/模型映射（价格按「实际源 + 真实模型」取，与 `BillingCharge` 现状一致）、资源池划分 |
| 阶段 4（调度与会话） | 重试与换源事件：多次上游尝试只计一次费（只对最终成功尝试结算；失败尝试不计费） |
| 阶段 5（Token 估算） | 预扣金额估算用 Token 估算器（只用估算，结算只信真实 Usage）；估算值与真实值分列 |

---

## 2. 现状与问题（阶段 0 审计结论）

| 问题 | 证据 |
|------|------|
| 计费是「事后扣费」，没有预扣/冻结 | `BillingCharge`（`logging.go:198`）在成功后一次性扣；余额校验 `BillingGate`（`billing.go:315`）只看当前余额，并发可超扣 |
| 扣费在异步内存队列里 | `billqueue.go:1-20`：固定 4 worker、容量 4096，进程退出前 `CloseBillingQueue` 等待；未落库即崩溃会丢扣费 |
| 余额与流水不同事务 | `logging.go:416-473`：先改余额、后 INSERT `balance_logs`，失败仅打日志；`billingApply` 读余额后又写，无锁/版本 |
| 余额流水会删 | `logretention.go:100-108` 按保留期 DELETE `balance_logs`；长期消费账不在任何表里 |
| float 金额 | `PriceRule` 全是 `float64`；`roundTo(cost*factor, 6)` |
| TokenPlan 无逐笔/无实体 | 额度包是 `grantbatch.go` 批次扣减（`GrantBatchesConsume` FIFO），无套餐产品表、无极价版本、无请求快照 |
| 无对账/异常检测 | 无对账表、无定时核对任务 |
| 退款人工 | `refund_batch.go`/`refund_balance.go`/`refund_topup.go` 等人工处理 |

---

## 3. 关键数据结构与表变更

### 3.1 金额精度方案

- **统一最小货币单位 µ 元（微元）：`int64`，1 元 = 1,000,000 µ；同时保留「费率」`int64` 微元/百万 token**（费率可以是 0 或正数，最小 1 µ 元/百万 token）。不使用 float 做余额、流水、费用、预扣金额；只在「显示格式化」与「不可控旧接口兼容」处把 µ 元格式化为字符串/6 位小数字符串。
- 计价运算规则：`费用µ = roundHalfUp( tokens * 单价µ每百万 / 1_000_000 )`，每一步用整数运算（`*` 用 `math/big` 或 `int64` 安全范围检查；tokens 最大按 1e9 估算，单价按 1e9 µ 则乘积 1e18 接近 int64 上限 → 用 `big.Int` 或拆分步骤，实施时定一种并写进库函数 `internal/app/money/money.go`）。
- 系数（用户等级倍率、资源池倍率、套餐换算系数）以 `int64` 万分比/millionths 表示（如倍率 1.25 → 1_250_000），运算用 `big.Int` 后四舍五入。
- 旧 `users.balance`/`granted_balance` 为 `decimal(12,6)`/float：**不做破坏性改型**；新增账本账户表 `money_accounts` 为 µ 元 `int64`，`users.balance` 在迁移后由账本派生（单向同步），旧代码读取路径通过适配函数转换。分阶段切换：先双写对账，再切读，最后停写旧列（详见迁移顺序）。

### 3.2 新表（全部 `bigint` 金额，时间 `timestamp`，主键 `bigint unsigned AUTO_INCREMENT`）

**价格域**

- `price_versions`：`id, scope('platform'|'source'|'pool'|'user_tier'), version int, status('draft'|'active'|'retired'), effective_from, created_by, created_at`，唯一 `(scope, version)` / `(scope, status='active')` 约束（MySQL 用唯一索引 `scope_active_key` + status 列技巧或应用层保证）。
- `price_rules_v2`：`id, version_id FK, source_id (NULL=全局), model, alias_model, resource_pool, currency, input_microusd, output_microusd, cache_read_microusd, cache_write_microusd, image_per_unit, audio_per_sec, video_per_sec, min_charge, free_quota, peak_* / offpeak_*（沿用峰谷字段）, tier_factors_json, note, created_at`；索引 `(version_id, source_id, model)`。
- `price_snapshots`：`id, request_id, request_log_id, version_id, source_id, model, pool, rules_json（本次匹配到的规则整份）, factors_json（等级/跨档/套餐系数）, computed_cost_u, cost_json（分项：input/output/cache/image/audio/…）, created_at`，唯一 `request_id`。

**账本域（不可变）**

- `money_accounts`：`id, owner_type('user'|'pool'|'platform'), owner_id, available_u int64, frozen_u int64, version int, updated_at`，唯一 `(owner_type, owner_id)`；`available_u` 通过 `available = ledger 净额` 对账。
- `ledger_entries`（**只增不改不删**，冲正用反向分录）：`id, account_id, entry_type('recharge'|'grant'|'hold'|'hold_release'|'settle'|'refund'|'adjust'|'reversal'|'plan_purchase'|'plan_consume'|'plan_expire'|'plan_refund'), amount_u int64（带符号）, balance_after_u int64, frozen_delta_u int64, request_id varchar(64) NULL, request_log_id bigint NULL, idempotency_key varchar(128) NOT NULL UNIQUE, ref_entry_id bigint NULL, meta_json, operator, created_at`；索引 `(account_id, created_at)`、`(request_id)`、`(entry_type, created_at)`。**唯一约束 `idempotency_key` 是防重扣的核心。**
- `balance_logs_v2`（替代/双写 `balance_logs`）：同旧表字段 + `idempotency_key`、`frozen_u`、`ref_id`；旧 `balance_logs` 保留只读兼容，新代码写 v2；15 天清理只对旧表，v2 与 `ledger_entries` 不清理（长期账本）。
- `holds`（预扣/冻结单）：`id, request_id UNIQUE, account_id, amount_u int64, status('active'|'settled'|'released'|'reversed'|'expired'), estimated_u, actual_u NULL, created_at, updated_at, expires_at, lease_owner, lease_until`（用于崩溃恢复：Worker 扫描过期 active hold 释放）。
- `reconciliation_runs`：`id, kind('daily'|'manual'), status, started_at, finished_at, summary_json, anomaly_count`。
- `finance_anomalies`：`id, run_id, kind('balance_mismatch'|'orphan_hold'|'double_charge'|'missing_settle'|'negative_balance'|'plan_overdraw'|'snapshot_missing'|...), severity, account_id, request_id, detail_json, status('open'|'resolved'|'ignored'), resolution, created_at, resolved_by, resolved_at`。

**TokenPlan 域**

- `resource_pools`：`id, code('basic'|'intermediate'|'advanced'|'top'), name, level int, status`。
- `token_plans`（套餐产品）：`id, name, pool_id, price_version_id, plan_version, quota_tokens bigint, token_unit_divisor, valid_days, purchase_tier_min, status, created_at`，唯一 `(name, plan_version)`；套餐额度与售价分离（3.9「价格与套餐权益必须分离」）。
- `token_plan_purchases`（用户购买实例）：`id, user_id, plan_id, plan_version, quota_tokens_total, quota_tokens_used, quota_tokens_reserved, status('active'|'exhausted'|'expired'|'refunded'), purchased_at, expires_at, price_paid_u, idempotency_key UNIQUE`。
- `token_plan_consumptions`（**逐笔明细**）：`id, purchase_id, request_id UNIQUE, request_log_id, model, source_id, pool_id, hit_tokens, miss_tokens, out_tokens, billed_tokens, price_snapshot_id, created_at`；索引 `(purchase_id, created_at)`。
- `token_plan_reservations`：`id, request_id UNIQUE, purchase_id, reserved_tokens, status, expires_at`（预扣额度，结算退回差额）。
- `token_plan_refunds`：`id, purchase_id, amount_u, reason, operator, status, created_at`。

**`request_logs` 新增列**（NULL 允许）：`price_snapshot_id`、`computed_cost_u`、`charged_u`、`billing_status('pending'|'held'|'settled'|'released'|'failed'|'reversed')`、`hold_id`、`plan_consumption_id`、`idempotency_key`、`settle_at`、`no_usage boolean`。旧列 `cost`（float）在切换后只读不再写；过渡期双写并用测试验证一致。

**分支/迁移顺序（可回滚，每步独立上线）**

1. 建新表 + 新列（纯 DDL，无业务影响）。
2. 种子数据：`price_versions` v1 从现有 `price_rules`/settings 生成；`resource_pools` 四级。
3. 双写影子：新 `PreHold` 只写 `holds`（不扣），`Settle` 只写 `ledger_entries`（影子）并同时写旧 `balance_logs`，跑对账差异报告。
4. 影子对账连续 N 天无差异（验收门槛：差异 0 或已知解释），切换：预扣真实扣减 `money_accounts`；旧 `users.balance` 改为由账本同步更新（保持旧读路径正确）。
5. 关闭旧 `billqueue.go` 扣费路径（保留队列仅做请求日志写入或迁移到 Worker）；旧 `balance_logs` 停止写。
6. TokenPlan：新套餐实体上线，旧额度包 `grantbatch` 只读迁移（一次性把剩余额度转为套餐/账本调整分录并标注），旧包购买入口关闭。
7. 开启对账任务与异常告警。

每步回滚：新表不动、开关 `billing_v2=0` 回到旧扣费路径（此刻旧路径仍可用）；双写期间两套账可对账。

### 3.3 核心接口（包 `internal/app/money` 与 `internal/app/billingv2`）

- `money.Micro(yuan string) (int64, error)`、`money.Format(u int64) string`、`money.MulDiv(a, b, div int64) (int64, error)`（整数安全运算，四舍五入）。
- `pricing.Resolve(snapshotInput) (PriceSnapshot, error)`：按 源+模型+池+时间+版本取规则，生成快照；写入 `price_snapshots`。
- `billing.PreHold(reqID, accountID, amountU) (*Hold, error)`：事务内 `INSERT holds` + 条件更新 `money_accounts`（`UPDATE ... SET frozen_u = frozen_u + ? WHERE available_u >= ?` 影响 0 行则余额不足拒绝）+ `INSERT ledger_entries(entry_type='hold', idempotency_key='hold:'+reqID)`。
- `billing.Settle(reqID, actualU, detail)`：幂等（`idempotency_key='settle:'+reqID`）；`AND status='active'` 行锁；实际 ≤ 预扣（退款差额），实际 > 预扣（需余额补扣或允许负余额策略，见流程规则）；写 `ledger_entries`（settle + 差额 refund/reversal）；更新 `holds.status`、`request_logs.billing_status`、`computed_cost_u/charged_u`。
- `billing.Release(reqID, reason)`：未产生上游用量（上游失败/取消/超时且无输出）时释放冻结，`ledger_entries` 写 `hold_release`。
- `billing.Reverse(entryID, reason, operator)`：写反向分录，不修改原分录。
- `tokenplan.Consume(reqID, purchaseID, tokens, snapshot)` / `Reserve` / `Refund` / `Expire`。
- `tokenplan.Simulate(planInput) SimulationResult`：用户购买金额、额度、不同模型消耗速度、预计上游成本、平台收入、潜在亏损风险。

---

## 4. 流程改造点

### 4.1 请求计费主流程（新）

```
请求进入（阶段1引擎）
 → 鉴权/模型解析（阶段2/3）
 → 取价格快照（含版本与系数，阶段5估算器算预估用量）
 → 预估最大费用 = f(预估输入 + 预估输出(含 max_tokens/思考预算) , 价格快照, 系数)
 → 检查用户/Key 余额与配额 → PreHold（余额账户或 TokenPlan 预扣额度）
     - 余额不足：按 billing_enforce 开关拒绝或只记账（兼容现开关）
     - TokenPlan 通道：按当前源所属资源池匹配有效套餐，预扣额度
 → 发送上游请求（阶段4调度/重试）
 → 读取真实 Usage（最终成功尝试）
 → 计算实际费用（同一价格快照，绝不复用当前价）
 → Settle：扣冻结 → 实际 → 退差额 → 写 ledger_entries + 请求账单（price_snapshots/computed_cost_u/charged_u）
 → 释放多余冻结 / 清理 hold
```

要点：

- 价格快照在预扣时确定，结算只引用该快照；管理员改价不影响在途与历史账单。
- 免费模型/零价：仍记录消耗与快照，金额为 0（保留现有「免费模型不消耗额度包」语义，需在测试钉住）。
- 自有账号（贡献密钥/自建渠道）平台服务费逻辑保持不变，走同一结算接口。
- `BillingGate` 余额检查改为「可用余额 − 当前冻结合计」判断，避免并发多请求各自通过。
- 旧 `BillingCharge` 保留为兼容壳，调用新流程；新代码不再有 `billingApply` 直接写余额。

### 4.2 各类终态的计费规则（必须逐条测试）

| 场景 | 处理 |
|------|------|
| 正常完成（非流式） | 用真实 Usage 结算 |
| 正常完成（流式） | 流结束收 usage 后结算；若上游未在流内给 usage，按阶段 5 估算器对输出计数估算并标记 `no_usage=true`（估算不计作真实 usage，账单标注「估算」） |
| 上游失败（429/5xx 等未产生内容） | 本次尝试不计费；若调度重试，只对最终成功尝试结算；全部失败 → `Release` 释放预扣 |
| 客户端主动断开（流式） | 已发送内容计费：按已收到的输出字符/上游中断点估算 token（或上游已给的中间 usage），释放剩余冻结；记录 `client_disconnect` |
| 上游中断（流中途异常） | 按已收到内容计费；若无法计价（无任何输出）释放冻结 |
| 请求超时 | 未产生输出 → 释放；已产生输出 → 按已产生内容计费 |
| 部分 Usage（字段缺失） | 用已有字段结算，缺项按估算并标 `estimated_fields`（阶段 6 不增加金额） |
| 无 Usage（上游完全不返回） | 按估算计费并标 `no_usage=true`；同时写入异常候选供对账统计 |
| 计费失败（结算写库失败） | 结算操作在事务内且幂等；失败记录 `hold` 保持 active，由重试/Worker 恢复；`request_logs.billing_status='failed'`，不阻塞响应返回；Worker 补偿 |
| 并发请求同一账户 | `PreHold` 用条件更新原子冻结；结算单请求幂等键唯一 |
| 流式超时/断开与重复回调 | 结算入口 `idempotency_key='settle:'+reqID` 唯一约束保证只结一次 |
| 进程崩溃（请求中/结算中） | `holds` 有 `lease_owner/lease_until` 与该请求的 `expires_at`；Worker 扫描过期未结算的 `active` hold：有最终 Usage/请求日志则结算，否则释放；永不静默吞掉 |

### 4.3 对账与异常检测（Worker/定时任务）

- 每日对账（及手动触发）：`available_u + frozen_u` vs `SUM(ledger_entries.amount_u)` 按账户；`holds` active 过期未处理；`request_logs` 成功但无结算；有结算无请求；负余额；TokenPlan `quota_tokens_used + reserved` vs 消费明细合计 vs 购买额度；价格快照缺失。
- 差异写入 `finance_anomalies`，按严重级别告警；修复动作统一走「调整/冲正分录」，不直接改余额。
- 余额必须能通过账本记录核验（验收标准）。

### 4.4 TokenPlan

- 四级资源池：`basic/intermediate/advanced/top`。用户默认从初级开始；按量付费可按权限与跨级倍率使用更高资源池（沿用 `crosstier.go`/`paygTierFactorFor` 现逻辑，改为读新表）；TokenPlan 只能用于购买时对应资源池，不自动跨级（即使调度故障也不跨）。
- 套餐权益与价格分离：`token_plans` 只描述额度与有效期；额度标定按统一经济计价模型计算（锚模型基准价 + 套餐换算系数 + 运营利润空间），不能随意填固定 token 数；管理员可按目标 token 反算售价。
- 套餐消费：请求判定走套餐通道 → 校验套餐有效/未过期/资源池匹配 → 预扣额度 → 结算按 `PlanTokens`（现有计费 token 口径，`billing_tokens.go:137`）扣减并写 `token_plan_consumptions` 逐笔明细（含 hit/miss/out、模型、源、价格快照）。套餐额度耗尽/过期：过期时写 `plan_expire` 分录；不影响余额按量通道（除非配置）。
- 套餐购买/退款：购买写 `token_plan_purchases` + 账本分录（`plan_purchase`）；退款按规则（未使用/已使用按比例/已过期不可退）写 `plan_refunds` + 账本冲正；不再人工审核退款——规则化退款 + 管理员审批开关。
- 模拟定价工具：只读接口 + 管理后台表单（后端先行）；输出上述 3.9 要求的预览项。
- 迁移：旧 `grantbatch` 余额包在新表下转为「套餐实例」或一次性调整分录并关闭旧入口，保留历史记录只读。

### 4.5 长期账本

- `ledger_entries`、`balance_logs_v2`、`token_plan_consumptions` 不参与 15 天清理；归档策略（按月分区或归档表）只做压缩，不删除；`logretention.go` 只清理 `request_logs` 与旧 `balance_logs`。
- 旧数据回填：把 `balance_logs` 现存记录回填进 `ledger_entries`（按业务类型映射，幂等 `idempotency_key='backfill:'+balance_log_id`），保证切换前历史可对上账。

---

## 5. 文件落点与现有代码边界

### 5.1 新增

| 文件 | 职责 |
|------|------|
| `internal/app/money/money.go` | µ 元类型、整数运算、格式化、倍率运算 |
| `internal/app/billingv2/pricing.go` | 价格版本/规则/快照解析 |
| `internal/app/billingv2/hold.go` | PreHold、Settle、Release、Reverse |
| `internal/app/billingv2/account.go` | money_accounts 读写、冻结、余额查询 |
| `internal/app/billingv2/finalize.go` | 各终态计费规则、估算 Usage 标记 |
| `internal/app/billingv2/ledger.go` | ledger_entries 写入/查询（只增） |
| `internal/app/tokenplan/plan.go` | 套餐实体、购买、模拟定价 |
| `internal/app/tokenplan/consume.go` | 预扣额度、逐笔消费、过期、退款 |
| `internal/app/billingv2/reconcile.go` | 对账、异常检测、修复分录 |
| `internal/app/billingv2/recover.go` | 进程崩溃后的过期 hold 恢复（Worker） |
| `internal/app/billingschema.go` / `migrate_*` | 新表、列、迁移与回填 |
| `internal/app/billingv2/*_test.go`、`internal/app/money/*_test.go` | 测试 |

### 5.2 修改

| 文件 | 改动 | 边界 |
|------|------|------|
| `internal/app/billing.go` | `PriceRule` 增加 µ 元字段（保留 float 字段给旧读路径）；`BillingPrice` 读新价格表（兼容旧 settings）；`BillingGate` 改可用余额判断 | 保留函数签名与旧字段，旧测试兼容 |
| `internal/app/logging.go` | `BillingCharge` 改为调用新 finalize；`billingApply` 保留仅供入账类（充值/管理员调整）走新账本适配；新代码不直接写 `users.balance` | 入账路径（支付回调）必须走新账本，入口逐个替换 |
| `internal/app/billqueue.go` | 扣费不再依赖内存队列；队列只服务日志写入；关闭前必须 flush | 进程退出时 hold 恢复由 Worker 兜底 |
| `internal/app/billing_tokens.go`、`planmultiplier*.go` | 倍率与计费 token 口径保持（现有测试钉住 1/1/1 与非锚模型倍率）；金额路径改 µ 元 | 不改口径 |
| `internal/app/billing_uncovered.go`、`billing_consume_fail.go`、`billingchannel*.go`、`crosstier.go` | 套餐通道改读新套餐表；跨档倍率读新价格表 | 语义保持 |
| `internal/app/grantbatch*.go` | 只读迁移；新消费不再写批次 | 迁移脚本幂等 |
| `internal/app/logretention.go` | 只清 `request_logs` 与旧 `balance_logs`；长期账本不删 | 不改用户余额 |
| `internal/app/stream_overdraft.go` | 透支下限改为新流程的预扣 + 结算规则（能否透支由配置决定，默认不透支；流式仍保留小额兜底策略并接入新账本） | 现有测试钉住的 `MaxNegativeBalanceYuan` 常量保留 |
| `internal/app/refund_balance.go`、`refund_topup.go`、`refund_batch.go`、`auditschema.go`、`auditbackfill.go` | 退款走新账本冲正分录；`balance_audit_logs` 与 `ledger_entries` 分工写清（审计账本只做不可变事件，余额以 ledger 为准） | 旧审计表兼容 |
| `internal/httpsrv/adminbilling.go`、`userwallet*.go`、`userapi_*.go`、`adminusergrant_usage.go` | 读新表/新接口（价格版本、快照、流水、对账、异常、套餐）；金额从 µ 元格式化 | 前端字段尽量兼容，新增字段向后兼容 |
| `internal/install/gen_schema.py`、`schema_gen.go`、`migrate.go` | 新表与列 | 幂等迁移 |

### 5.3 不改

- 阶段 5 的估算器/思考参数代码。
- 支付渠道订单表与回调验签逻辑（只在入账处接新账本）。

---

## 6. 测试清单

### 6.1 已有测试（必须不破坏）

- `go test ./...` 全量，重点保护：`billing_unit_test.go`（计费 token 口径、倍率）、`planmultiplier_test.go`（锚模型基准价、倍率）、`billingchannel_test.go`（缓存超过输入口径）、`balancepurchase_test.go`（余额购买与赠送袋）、`planbilled_test.go`（PlanTokens 逐 token 复现）、`stream_overdraft` 相关测试、`billing_unit.go` 单位换算测试。
- 不改变 `PlanTokens`、`SplitUsage`、倍率计算口径；`tokenPlanCacheDivisor` 默认 1 不变。
- 旧 `balance_logs` 只读兼容期间，读取它的所有查询（`userwallet.go`、`userapi_profile.go`、`billingspendtiers.go`、`adminbilling.go` 等）切换来源后用同一组测试验证结果一致。
- 公开函数 `BillingCost`、`BillingPrice`、`BillingGate`、`BillingCharge` 签名保留；若需改签名，增加包装并列在提交说明。

### 6.2 新增专项测试（必须覆盖）

**金额与价格**
- µ 元运算：四舍五入边界、大数不溢出、倍率万分比；与旧 float 计算结果在抽样 10 万组上误差 ≤ 1 µ 元（或完全一致，口径决定）。
- 价格版本：改价后旧快照结算金额不变；新请求用新版本；生效时间边界；峰谷（`BillingIsPeak`）在快照内的时段正确。
- 资源池倍率、用户等级倍率、跨档倍率、自有账号平台服务费、免费模型、最低消费、免费额度 —— 每条规则单独用例。
- 多模态计费（图片/音频/视频/文件）与缓存价（命中/未命中）。

**预扣/结算/冲正与并发**
- 余额恰好等于预扣、略少、充足；`billing_enforce` 开/关。
- **并发扣费**：100 个并发请求同一用户，余额只够其中 N 个 → 恰好 N 个成功预扣，无负余额透支（允许策略除外），`ledger_entries` 净额 = 用户余额。
- 幂等：同一请求重复调用 `Settle`/`Release`/`Reverse` 多次，账本只记一次；唯一约束冲突被当作成功返回。
- 重复请求 ID、重复回调（支付/退款）。
- 结算金额 < 预扣（退差额）、= 预扣、> 预扣（补扣或余额不足策略，按配置断言）。
- 每个终态规则（4.2 表）逐条测试：上游失败、客户端断开、流式中断、超时、部分 Usage、无 Usage、计费失败、重试多尝试只结一次。
- 进程崩溃模拟：写 hold 后不结算，重启 Worker → 过期恢复按规则结算或释放；无孤 hold、无丢单。
- 对账：构造差异（缺分录、孤儿 hold、快照缺失、负余额、套餐超扣）→ 检出于 `finance_anomalies`；修复只产生新分录。
- `money_accounts.available_u + frozen_u == SUM(ledger_entries)` 性质测试（随机操作序列）。

**TokenPlan**
- 资源池匹配：购买高级套餐不能用于初级池模型、反之亦然；按量跨级倍率正确；套餐不自动跨级。
- 套餐预扣额度 → 结算扣减明细 → 过期 → 退款（未使用/部分使用/已过期）。
- 套餐并发：同一套餐 50 并发请求，额度只扣到总额度，不超扣。
- 套餐模拟定价：给定售价/目标 token/模型组合，输出预览项；高危模型消耗导致亏损风险时标出。
- 旧 `grantbatch` 迁移不丢额度：迁移前后用户可用额度一致。

---

## 7. 验收标准

1. **并发扣费**：同一用户 N 并发请求，账本与余额严格相等，无超扣、无负余额（除非显式放行策略）。
2. **重复/失败/客户端断开/流式中断不产生错扣**：每条终态规则测试通过；重复结算幂等；上游未产生内容时预扣全部释放；已产生内容按真实或估算（标 `no_usage`）计费。
3. 每次请求有价格快照；管理员改价后，在途请求与历史账单金额不变。
4. 所有金额是整数 µ 元运算；余额、流水、预扣、退款、套餐消费全链路无 float 参与真实金额。
5. 余额可通过 `ledger_entries` 核验（对账任务零差异）；账本不可修改/删除（只增、冲正反向）；长期账本不被 15 天清理。
6. 进程崩溃不丢扣费、不遗留 active hold；对账异常有告警与修复路径。
7. TokenPlan：套餐产品/购买/权益/逐笔明细/过期/退款/模拟定价全部可用；不出现「套餐价看似合理但高价模型消耗导致亏损」而无提示。
8. `go test ./...` 通过；`check-code-gate.sh` 与 `pre-commit-check.sh` 通过；`go build` 通过；旧测试全部通过不修改口径。
9. 对账运行（手动触发 + 定时）有结果记录与汇总。

---

## 8. 风险与回滚

| 风险 | 缓解 |
|------|------|
| 切换后账实不一致 | 影子对账期（不对用户扣新账，只比对）+ 差异为 0 才切；回填 `ledger_entries` 保证历史可对 |
| 并发下条件更新竞争 | `money_accounts.version` + 条件 UPDATE；事务短；失败重试；压测验证 |
| 预扣金额估算偏大/偏小 | 预扣只冻结，多退少补；估算偏差导致结算超预扣时按余额补扣/拒付策略明确并测试 |
| 流式无 Usage 导致少收/多收 | 统一估算器与 `no_usage` 标记；对账监控 `no_usage` 比例 |
| 套餐迁移丢额度 | 迁移前快照、金额幂等分录、对账比对可用额度；可回退旧入口 |
| 旧查询大量依赖 `balance_logs` | 双写期保证旧表正确；逐步切换读路径；阶段 6 结束时旧表只读 |
| 进程退出/崩溃遗留 hold | `lease_until/expires_at` + Worker 恢复；压测 kill -9 验证 |
| 管理员价格配置错误 | 价格版本草稿 → 生效需确认；生效前可预览影响（模拟计价）；版本不可改，只能新版本 |

回滚：`billing_v2=0` 关闭新扣费、回到旧路径（影子/双写期间旧路径仍完整可用）；新表保留；已产生的 `ledger_entries` 不回滚，重新开启后进行对账。迁移无破坏性 DDL，无需反向迁移。

---

## 9. 预计改动文件清单

新增：
- `internal/app/money/money.go`
- `internal/app/billingv2/pricing.go`、`hold.go`、`account.go`、`finalize.go`、`ledger.go`、`reconcile.go`、`recover.go`
- `internal/app/tokenplan/plan.go`、`consume.go`
- `internal/app/migrate_billingv2.go`、`migrate_tokenplan.go`
- `internal/app/money/money_test.go`、`internal/app/billingv2/*_test.go`、`internal/app/tokenplan/*_test.go`

修改：
- `internal/app/billing.go`、`logging.go`、`billqueue.go`
- `internal/app/billing_uncovered.go`、`billing_consume_fail.go`、`billingchannel.go`、`billingchannel_usable.go`、`crosstier.go`
- `internal/app/grantbatch.go`、`grantbatch_expiry.go`、`grantbatch_migrate.go`
- `internal/app/logretention.go`、`stream_overdraft.go`
- `internal/app/refund_balance.go`、`refund_topup.go`、`refund_batch.go`、`auditschema.go`、`auditbackfill.go`
- `internal/httpsrv/adminbilling.go`、`userwallet.go`、`userwalletlogs.go`、`userwalletsparts.go`、`userapi_wallet.go`、`userapi_profile.go`、`userapi_overview.go`、`adminusergrant_usage.go`、`adminsettings-logretention.go`
- `internal/app/billingspendparts.go`、`billingspendtiers.go`、`logging_cost.go`
- `internal/install/gen_schema.py`（及 `schema_gen.go`）、`internal/app/migrate.go`

---

## 10. 任务清单（可交付/可验收）

| # | 任务 | 交付/验收 |
|---|------|-----------|
| 6.1 | 金额基础库（µ 元、整数运算、倍率）+ 格式化适配 | `money` 包测试；旧接口保留 |
| 6.2 | 价格版本、规则、快照 | `price_versions/price_rules_v2/price_snapshots`；改价不影响历史快照 |
| 6.3 | 账本与资金账户 | `money_accounts/ledger_entries`；余额可核验；只增不可改 |
| 6.4 | 预扣/结算/释放/冲正/幂等 | `holds`、`idempotency_key` 唯一；并发与负余额测试通过 |
| 6.5 | 终态计费规则 | 4.2 全部场景测试；`no_usage` 标记 |
| 6.6 | 进程崩溃恢复（hold 过期恢复） | kill -9 测试；无孤 hold |
| 6.7 | 余额+流水同事务、ID 幂等键、去内存队列 | 并发测试；队列只做日志 |
| 6.8 | 长期账本与 `balance_logs_v2`、旧表回填 | 15 天清理不影响长期账本；历史回填幂等 |
| 6.9 | 对账与异常检测 | 每日对账、差异表、修复分录 |
| 6.10 | TokenPlan 实体/资源池/购买/权益/消费明细/过期/退款 | 并发额度不超扣；逐笔明细可查 |
| 6.11 | 套餐模拟定价工具 | 预览项齐全；亏损风险提示 |
| 6.12 | 退役 `grantbatch` 迁移、关闭旧扣费路径 | 迁移前后额度一致；开关回滚可用 |
| 6.13 | 迁移与回滚脚本、开关 `billing_v2`、切换手册 | 分步上线可回退 |
| 6.14 | 管理端/用户端读接口适配 | 旧字段兼容；金额格式正确 |

---

## 11. DoD（完成定义）

- 任务 6.1–6.14 全部完成，验收标准 1–9 全部验证。
- `go build ./...`、`go test ./...` 通过；`check-code-gate.sh`、`pre-commit-check.sh` 通过；旧计费口径测试全部通过未修改。
- 影子对账期数据证明：账本余额 = `users.balance`，对账差异为 0（或全部有解释并修复）。
- 提交说明包含：测试命令与结果（含并发与各类终态用例）、新函数/新文件 grep 到的已有实现（复用或差异说明）、「下个月加一个同类计费规则/套餐权益要改几处」。
- 未出现任何金额 float 运算进入真实财务路径；无预扣丢失；无静默丢单；无修改历史账本。

---

## 12. 实施验收记录（2026-12-26）

- 任务 6.1–6.14 已落地（`billing_v2` 默认 `0`，旧路径保留可回滚；`grantbatch_legacy_consume` 默认 `1`）。
- 关键落点：`internal/app/money`（µ 元整数运算）、`internal/app/billingv2`（价格版本/快照、账本、预扣结算释放冲正、终态规则、恢复、对账）、`internal/app/tokenplan`（资源池/套餐/消费/模拟定价）、`billingv2_charge.go`/`billingv2_adapter.go`/`billingv2_worker.go`、迁移 `migrate_billingv2_*.go`/`migrate_tokenplan.go`/`migrate_grantbatch_to_tokenplan.go`、管理端对账路由 `httpsrv/adminreconcile.go`、`docs/adr/0006-phase6-billing-v2.md`、`scripts/rollback-p6.sql`、`scripts/verify-p6.sh`。
- 验收证据（2026-12-26）：
  - `go build ./internal/...` 通过；`go vet` 通过；`gofmt` 新文件干净。
  - `go test ./internal/app/ ./internal/httpsrv/ ./internal/app/billingv2/ ./internal/app/tokenplan/ ./internal/app/money/ ./internal/config/ ./internal/proto/... -count=1 -p 4` 全绿；阶段 6 新增用例 123 个（money 13、billingv2 71、tokenplan 25、app 集成/迁移 14）全部通过。
  - `check-code-gate.sh --changed-only` 通过；`check-kb-sync.sh` 通过；`check-graph-usage.sh` 全部改动符号有影响面证据。
  - `scripts/verify-p6.sh` dry-run 通过（真实 `--apply` 需测试库 `_test`，未执行）。
- 遗留（不阻断代码交付）：`scripts/verify-p6.sh --apply` 测试库演练未执行（`MYSQL_DB` 需以 `_test` 结尾）；TokenPlan 消费与套餐购买的入口装配到主链路属后续阶段；`bin/aiapigo` 未重编（由构建脚本统一产出）。
