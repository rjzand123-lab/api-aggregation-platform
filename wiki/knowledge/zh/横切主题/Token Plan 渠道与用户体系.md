---
kind: cross_cutting
name: Token Plan 渠道与用户体系
category: cross_cutting
scope:
    - 'internal/app/billingchannel.go'
    - 'internal/app/crosstier.go'
    - 'internal/app/freedaily.go'
    - 'internal/app/product_parts.go'
source_files:
    - internal/app/billingchannel.go
    - internal/app/crosstier.go
    - internal/app/freedaily.go
    - internal/app/billing_part3.go
    - internal/app/billing_tokens.go
    - internal/app/product_parts.go
    - internal/app/migrate_products_parts.go
    - internal/app/migrate_grant_parts.go
    - internal/app/partexhaust_count.go
    - internal/app/usergrant/grant.go
    - internal/app/usergrant/store_consume_parts.go
    - internal/app/planmultiplier_tier.go
---

## Token Plan 渠道与用户体系

> 原 `docs/token-plan/渠道与用户体系.md` 与 `实现清单.md` 的生效规则已迁入本卡，
> 本卡不再依赖这两个文件。
> 包倍率 R、BASE 与比价推导的正文只在 [Token Plan 产品规则体系](Token Plan 产品规则体系.md)；
> 跨模型折算与风控见 [Token Plan 跨模型折算与风控](Token Plan 跨模型折算与风控.md)；
> 各价位额度见 [Token Plan 四档包额度与包模板](Token Plan 四档包额度与包模板.md)；
> 对外话术与禁用表述见 [Token Plan 对外口径与禁用表述](Token Plan 对外口径与禁用表述.md)。

**现行参数**：`PlanBaseUnit=0.20561`、`PlanBaseUnitBalanced=0.15416`、
`PlanBaseUnitBalancedLite=0.17879`；`planTierMultiplier` 四档倍率与跨模型分母的数值
统一见 [Token Plan 产品规则体系](Token Plan 产品规则体系.md) 开头，本卡不复制第二份；
商品迁移标记 `plan_base_unit_v3`。

### 四个渠道档位

| 档位 | tier_mask | 对外表述 | 谁能用 |
|---|---|---|---|
| 初级 | 1 | 初级经济渠道，适合轻量任务 | 免费用户每日赠送；付费用户可购买初级包 |
| 中级 | 2 | 标准渠道 | 付费用户 |
| 高级 | 4 | 高级渠道 | 付费用户 |
| 最高 | 8 | 最高渠道 | 付费用户 |

四档的包倍率 R、全峰理论单价、相对按量价/官方价比例统一见产品规则体系卡的四档表，
本卡不复制第二张价格表。旧的 0.6053/0.7450/0.8382 是异量纲旧数，不得再用。

> **对外只说「不同渠道定位不同」**：初级渠道面向轻量任务，模型能力与稳定性低于中高级渠道。
> **不得**提及上游采购成本、渠道来源、账号池等内部信息。R<1 不代表按官方价源跑也有毛利；
> 「包不得无条件路由到官方价源」仍是硬约束；旧 BASE 0.1644 下的「亏 11%~82%」不得继续引用。

### 两类用户，两种计费状态

| 用户类型 | 判定口径 | 可用通道 | 可用渠道 |
|---|---|---|---|
| 免费用户 | 未充值余额（balance ≤ 0）且无任何 Token Plan | 只有 Token Plan（日额度） | 仅初级 |
| 付费用户 | 充值余额 > 0，**或**持有任意 Token Plan | 余额通道 或 Token Plan 通道 | 按所购包/密钥勾选 |

| 状态 | 判定 | 计费方式 |
|---|---|---|
| 按量付费（未买包） | 有余额，无可用包 | 余额通道，**乘按量倍率** |
| 包内消费 | 有可用包且未锁定档位 | Token Plan 通道，**不乘按量倍率**，扣**合计额度** |

> 通道选择的实现在 `internal/app/billingchannel.go:155` 的 `PickBillingChannel`；
> 余额门与本函数同源（`BillingGate` 直接用它的结论），否则会出现「门按包放行、
> 通道却扣余额」的资损形态。完整顺序（手动模式 → 有非每日包 → 免费日额度 → 余额）
> 见 [双通道计费体系](双通道计费体系.md) 与 [密钥计费方式与消耗顺序](密钥计费方式与消耗顺序.md)。
>
> **2026-12-08 起「锁定档位 → 走余额」这个分支已被移除**：权限归权限
> （`EffectiveTierMask`）、口袋归口袋（密钥计费方式 tab）。存量锁定密钥由
> `MigrateBillingMode` 一次性改写成「按量付费」，扣费口袋不变。该开关不改变任何倍率定义。

### 免费用户日额度

| 项目 | 规则 |
|---|---|
| 额度 | 每天 **1000 万 token**（`FreeDailyTokens = 10_000_000`，`internal/app/freedaily.go:59`，单一合计池） |
| 单位 | **额度就是 token 总数**，无需再乘 6.135 或换算成「原始 token」 |
| 输出限制 | **不单独限制日输出**；调用 Flash 时输入（含缓存命中）与输出按实际 token 数累加，调非锚模型另乘跨模型倍率 |
| 有效期 | 当日 23:59:59 到期 |
| 清零 | 到期自动失效，**不累积、不结转** |
| 渠道 | 仅初级渠道（tier_mask=1） |
| 转赠 | 不可转赠、不可跨渠道使用 |
| 实现 | 每天给免费用户发一份当天到期的 Token Plan（`internal/app/freedaily.go`） |

> 为什么不再写「约合 6135 万原始 token」：2026-12-07 起 `tokenPlanCacheDivisor=1`、
> `planBillPerRaw()=1`，免费日额度与付费包一样是合计 token。1000 万就是批次的
> `token_limit`；历史上的 0.163 折算只用于解释旧数据迁移。它也与「全峰初级 10 元商品值
> 121,589,417 token」无关——商品额度由售价、BASE、R 决定，免费额度是独立常数。

### 按量付费倍率（只适用于「充值未买包」）

| 渠道 | 按量倍率 |
|---|---|
| 初级渠道 | ×0.5 |
| 中级渠道 | ×1.3 |
| 高级渠道 | ×1.6 |
| 最高渠道 | ×2.0 |

```
单次费用 = Σ(各分项实际 token 量 × 该分项基础分项价 × 按量倍率) / 1_000_000
```

**基础分项价从 `price_rules` 表读**（`deepseek-flash` 峰价库内值为
**缓存命中 0.032026 / 未命中 1.601304 / 输出 6.405216** 元每百万，谷价
**0.0160 / 0.80 / 3.20**，按峰谷占比合成代表价后参与计算）。字段顺序在计算与文档中都要写清：
缓存命中、未命中输入、输出。

> **关键区分**：`price_rules` 的挂牌价同时是**余额通道的计价依据**和**跨模型折算的分子**；
> 跨模型折算的分母固定是锚模型**峰谷加权**价（**0.019333 / 0.966667 / 3.866667**）。
> 按量付费不碰折算分母，只用挂牌价 × 按量倍率。要分清「按量倍率 0.5」与「包倍率 R
> 0.400」不是同一个数。旧的「Plan 分项售价 0.05 / 2.60 / 8.80」已作废。

### 跨档倍率（按量通道）的现状与目标

| 项 | 现状 | 目标 |
|---|---|---|
| 跨档倍率 | 按「用户等级 vs 源档位」之差取 1.0/1.3/1.6/2.0，**向下调用恒 1.0** | 改为按「实际使用渠道」取 0.5/1.3/1.6/2.0，向下调用按 0.5 折算 |
| 免费用户 | 已按 level < LevelPaid 发日额度 | 每天 1000 万合计 token；不再使用旧计费折算 |
| 包内通道 | 已有可用包就走 Token Plan | 不变，但扣的是**合计额度**（不再分三项） |
| 包倍率 | 已统一到 `planmultiplier_tier.go` | 2026-12-11 起为 **0.400 / 0.410 / 0.466 / 0.477** |

「向下 ×0.5」仍是**未实现**的目标：`CrossTierFactor`（`internal/app/crosstier.go:59`）在
`span <= 0` 时直接返回 1.0（表 `crossTierFactors = []float64{1.0, 1.3, 1.6, 2.0}`，同文件 `:49`）。
这是余额通道的金额倍率，与包倍率 R 是两套东西。

### 实现现状与差距

| 项 | 现状 | 差距 |
|---|---|---|
| 双通道计费 | 已实现（`internal/app/billingchannel.go`） | — |
| 免费日额度 1000 万 | 已实现（`internal/app/freedaily.go`） | 单一合计 token；不再乘历史 0.163 |
| 单一合计池扣减 | 已实现（`TokenPlanTokens` / `planBilledTokens`） | 历史分项路径仅为兼容旧批次保留，新包不得再产生分项批次 |
| 商品额度标定 | 已实现（48 个两版商品按可用 token 入库） | 按版本/档位取 BASE，`planBillPerRaw()=1`；v3/v4 是历史重算记录，当前额度用脚本与商品表核对 |
| 跨模型倍率 | 已实现并接入合计池与分项两条路径 | 分母随 2026-12-10 峰价更新；日上限与首次确认仍未实现 |
| 包倍率唯一定义 | 已实现（`planmultiplier_tier.go`，经 `?route=plan_pricing` 下发） | — |
| 用尽口径切换 | 已实现（`partexhaust_policy`，后台可切） | 单一池下**无意义**，需下线或标注只对历史分项包生效 |
| 每日跨模型上限 | **未实现** | **需新增风控**（当前最大的资损口子） |
| 首次使用确认弹窗 | **未实现** | 需新增 `user_cross_model_ack` |
| 按量倍率 | 跨档倍率 1.3/1.6/2.0 已实现（`crosstier.go`） | 初级档需支持 ×0.5 向下折扣 |

> 区分「未实现」与「已实现但口径要收尾」：前者影响额度是否可信，后者影响风控与体验。

### 数据结构：单一合计池不需要新增列

用现有的 `token_limit` / `token_used` 即可：

```sql
-- 现行口径：只有一列额度，扣减按合计 token 累加（非锚模型先乘跨模型倍率）
-- products.token_limit          入库额度（即可用 token），由脚本 --csv 输出
-- user_extra_grant_batches.token_limit / token_used
```

**遗留的分项列不要急着删**（库里仍有 `token_limit_hit/miss/out`、
`token_used_hit/miss/out`、`products.tokens_hit/miss/out`）：

1. **新商品的分项列必须保持全 0**。`HasParts()`（`internal/app/product_parts.go:26`）的判据是
   「三项之和 > 0」，全 0 精确等价于「这是合计池批次」，扣减自然走单列路径。
2. **不要回填**。若迁移时按基准成色把 `token_limit` 拆进三列，所有包的扣减口径会在启动瞬间
   变掉，用户看到「同样调用一次，额度掉得快了 5 倍」而数字没变。
3. 删列是独立动作，等分项代码路径整体下线后再做；在那之前**新增包绝不能带分项额度**
   （后台表单只留一个额度输入框）。

```
任何新包：分项三列必须为 0，token_limit 就是唯一额度来源
历史分项包（若有）：仍按三项独立扣，行为不变
```

分项包与合计池包**可以共存**：`HasParts()` 按批次判定，两种包能在同一次扣减里各按各的
口径记账，所以下线分项是渐进的。

### 扣减逻辑

用量拆分（`cached := clamp(u.Cached, 0, u.Prompt)`、`miss := u.Prompt - cached`）与
扣减合成（三项各乘倍率后**加总扣同一个池子**）的正文只在
[Token Plan 单一合计池扣减](Token Plan 单一合计池扣减.md) 与
[跨模型分项倍率](跨模型分项倍率.md) 维护，本卡不复制。

这里只记两条与「渠道/实现」直接相关的判定：

- **兼容分项包**：分项三列全 0 的批次走单列 `TokenPlanTokens`；判定必须用
  「三项额度之和 > 0」而不是 `token_limit > 0`——分项包的 `token_limit` 仍写三项之和
  作为镜像，两者都大于 0，用它区分必然判错。
- **钳负是必要的**：上游改字段口径时会出现 `Cached > Prompt` 或负 token，
  不钳会算出负的未命中量，把额度「倒赚」回去。

### 不改的东西

1. **权限判定链**（`auth_part2.go` 的 `buildClient`）不动。
2. **余额通道计价公式**不动，只补初级 ×0.5 的下向折扣（现有是「向下调用不加价」，
   需改为「向下调用按 0.5 折算」）。
3. **限速（RPM）**不动。
4. **免费日额度的发放机制**不动；其 1000 万额度现在就是合计 token，与付费包使用同一扣减路径。

> 第 2 条的按量 ×0.5 与包倍率 R（初级 **0.400**）是**两个不同的东西**：
> 前者作用于余额通道的金额，后者作用于 Token Plan 的额度。别因为都出现在「初级」那一行
> 就合并，也不要把历史 C=0.55 当成现行 R。

### 验收标准

| 用例 | 期望 |
|---|---|
| 全峰初级 10 元包 | `token_limit` = **121,589,417**（实际 9.80 元入门包为 119,157,629） |
| 全峰最高 19.60 元包 | `token_limit` = **199,845,079** |
| 48 个包全表 | 与 `plan-calc.py --version both` 的「额度token(入库)」列逐字一致；均衡版按档位选 BASE |
| 锚模型 100 万原始 token（缓存不打折） | 扣 100 万（= 未命中 + 输出 + 命中，逐 token 计入） |
| v4-pro 测试价 0.30 / 9.00 / 27.00 | 按 **15.5172 / 9.3103 / 6.9828** 倍折算后**加总**扣一个池子 |
| 合计额度扣完 | 拒绝，提示「包内额度已用尽」，不再报「某项不足」 |
| 历史分项包（若有） | 回落分项口径，额度不突变 |
| 跨模型日累计超 10% | 拒绝，锚模型仍可用（**上限上线后**才适用） |
| 免费用户 | 1000 万/日（额度=原始 token 总数），不单独限制日输出，23:59 清零 |
| 全表复算 | `plan-calc.py --version both` 输出与四档包额度卡逐字一致 |

### 改口径时的复核清单

1. 改 `planTierMultiplier`（R）、三个 `PlanBaseUnit*`（按版本/档位）或 `planBillPerRaw`
   （当前恒为 1）。历史 C 与现行 R 的换算只按产品规则体系卡的四档表，
   不要直接把 C 填进返回值。
2. 跑 `python3 scripts/plan-calc.py --version both`，把「额度token(入库)」列同步到
   [Token Plan 四档包额度与包模板](Token Plan 四档包额度与包模板.md)。
3. 需要更新导入文件时，分别跑 `--csv --version 100` 与 `--csv --version 50`；
   线上既有商品的重算走幂等迁移（历史上为 v3/v4），并核对实际影响行数，
   不能只改 CSV 不改库；若当前 R 还没有对应的新迁移，需要另做未售商品重算。
4. 若改的是锚模型峰价，同步跨模型分母与倍率表；若只改 R/BASE，跨模型分母不变。
   注意 BASE 的库内六位小数峰价与分母的三位小数代码常量不要互相替代。
5. 检查前端变量表与验算文案是否从接口读取 B/C，不写死价格；B 需保留 5 位小数、
   C 至少显示 4 位，否则用户复算对不上。
6. 跑相关 Go 测试：`planmultiplier_test.go`、`planpricing_consistency_test.go`、
   `productquote_db_test.go` 等会钉住倍率、额度与「包比按量便宜」。测试中的商品额度样例
   若写死，必须随本次迁移同步；不要为了让旧断言通过而改公式。

## 复核记录

- 2026-12-10（v3 迁移）：`migrate_planbase_v3.go` 排在 v2 之后（v2 不区分均衡版），
  按 `PlanBaseUnitForProduct` 区分版本重算 48 个未售商品，`math.Round` 取整，已售批次不动。
- 2026-12-11（文档迁入）：原 `docs/token-plan/渠道与用户体系.md` 与 `实现清单.md` 的
  规则正文并入本卡，本卡自此自足。
- 2026-12-11（倍率上调）：四档 R 由 0.24444444/0.37555556/0.56888889/0.80 上调为 0.400/0.410/0.466/0.477；本卡数值已按新 R 重算。
