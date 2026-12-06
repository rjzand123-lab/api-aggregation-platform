---
kind: cross_cutting
name: Token Plan 分项额度扣减
category: cross_cutting
scope:
    - 'internal/app/usergrant/**'
    - 'internal/app/planmultiplier*.go'
    - 'internal/app/migrate_grant_parts.go'
source_files:
    - internal/app/migrate_grant_parts.go
    - internal/app/planmultiplier.go
    - internal/app/planmultiplier_tier.go
    - internal/app/usergrant/grant_parts.go
    - internal/app/planmultiplier_parts.go
    - internal/app/usergrant/grant_parts.go
    - internal/app/usergrant/grant_parts_remain.go
    - internal/app/usergrant/grant_exhaust.go
    - internal/app/usergrant/grantset_agg.go
    - internal/app/usergrant/store_consume_parts.go
    - internal/app/usergrant/part_usage.go
    - internal/app/usergrant/store_consume_parts_alloc.go
    - internal/app/usergrant/store_consume_parts_order.go
    - internal/app/usergrant/store_consume_parts_single.go
    - internal/app/usergrant/part_usage.go
    - internal/app/usergrant/grant_exhaust_count.go
    - internal/app/partexhaust_policy.go
    - internal/app/partexhaust_count.go
---

## Token Plan 分项额度扣减（2026-12-06）

额度包从「单列 token_limit」改为**三项分项额度**（缓存命中输入 / 未命中输入 / 输出），
三项各自独立扣减。规则口径见 `docs/token-plan/`。

### 为什么要分项

旧口径 `未命中 + 输出 + 缓存/10` 把三种价格差 176 倍的用量压成一个数字，
导致卖包时无法分项列示、跨模型折算无法按分项执行。分项后三项各有上限与已用列
（`token_limit_hit/miss/out` + `token_used_hit/miss/out`，见
`migrate_grant_parts.go`，幂等，存量行默认 0）。

### 两个量纲，绝不能混（本卡最重要的一条）

| 量 | 定义 | 用在哪 |
|---|---|---|
| `TokenPlanTokens` | 未命中 + 输出 + 缓存/10（旧口径，计费 token） | **历史包扣减** |
| `EquivalentTokens` | (hit×0.05 + miss×2.6 + out×8.8) / 0.398（金额加权） | **分项包扣减 + ratio 分母** |

两者只在基准成色（90%/8.5%/1.5%）下相等。项目实测画像（命中 96.4%）下差 **3.37 倍**。

> **2026-12-06 注意：`EquivalentTokens` 的常数没跟着口径重定改。**
> `usergrant` 包里的 `PartPriceHit/Miss/Out = 0.05/2.60/8.80` 与
> `PlanBasePrice = 0.398` 仍是**虚拟售价口径**，而包额度的标定基准已经
> 换成官方峰价 0.1518（见「包倍率与额度标定」卡）。
>
> 为什么可以不改：`EquivalentTokens` 只被用作**比值**——`total` 与
> `Deducted` 两边同乘一套常数，除以同一个 `PlanBasePrice`，
> 常数整体缩放会在 `Leftover = total - Deducted` 与 `ratio = Leftover/total`
> 里约掉。它回答的是「三项按价值折算后的等价量」，不是「这个包值多少钱」。
> 真正决定「卖多少钱给多少量」的是 `app.PlanBaseUnit`。
>
> 但**不要**把 0.398 当成「包基准价」引用——那是两回事，混用会把
> 额度标定算错 2.6 倍（0.398/0.1518）。

- 历史包（三项全 0）的 `token_limit` 是按**旧口径**标定的，必须用 `TokenPlanTokens` 扣。
  用 `EquivalentTokens` 会让存量用户额度掉快 3.37 倍，而额度数字没变，运营无从解释。
- 分项包用 `EquivalentTokens`（金额加权）。
- `singleNeed` 由 app 层算好传入（`usergrant` 不能 import app，循环依赖）。

### ratio 必须金额加权（资损级）

app 层 `settleUncoveredTokens` 用 `ratio = Leftover/total` 切金额。
若 total 用 token 个数和，等于把最贵的输出按最便宜的命中权重收费：
实测画像下只有输出未覆盖时，token 个数口径 0.50%、金额加权 24.02%，
**差 48 倍，少收 97.9% 应收款且不报错**。所以 `planPartUnits` 用
`EquivalentTokens(u.Scaled(m))`。

### 用尽判定可切换（产品取舍，2026-12-06 已可运营）

`grant_exhaust.go` 的 `PartExhaustPolicy`，默认 `PolicyAnyPart`：

- `PolicyAnyPart`（默认）：三项任一项满即算用尽。安全（不会出现分项为 0 却放行），
  但偏科用户极早停摆——纯输出用户只能用到名义额度的 **1%**
  （2026-12-06 比例从 90/8.5/1.5 改为 93/6/1，输出份从 1.5% 降到 1%）。
- `PolicyTotal`：三项折算等价总量，总量扣完才算。友好，但有「输出额度为 0 却仍放行」的窗口。

**已从「改代码的包级开关」改为运行期配置**（需求：可运营、可观测、可回退）：

| 关注点 | 实现 |
|---|---|
| 配置来源 | settings 键 `part_exhaust_policy`（0/1），未配置或非法值回落 0 并打告警 |
| 同步 | `app/partexhaust_policy.go` 的 `syncPartExhaustPolicy`，调度器每分钟一次 |
| 并发安全 | 判定侧读 `atomic.Int32`（`Exhausted()` 一次请求能调几十次，加锁不可接受） |
| 后台入口 | 系统设置 →「额度包口径」，`?route=part_exhaust_set` |

**可观测性**：`grant_exhaust_count.go` 的 `PartPolicyDivergence()` 判据是
「某分项已耗尽 且 三项等价总量仍有余额」——满足它的每一次扣减在 AnyPart 下必然
被停、在 Total 下必然能跑，所以它的计数就是「切换后能多放行多少次调用」的**精确值**。
计数走「进程内原子累加 + 每分钟落库 settings.part_exhaust_policy_count」，热路径零查库
（逐条比过 usage_daily / usage_totals，两者主键与量纲都不合适，见
`partexhaust_count.go` 文件头）。

判定必须用**扣减后**的状态：`takeParts` 把扣减量回写进 `Grant.TokenUsed*`，
否则 `observe` 看到的是上一次调用的结论，会把同一次分歧重复记进相邻两次请求。

各画像下 10 元初级包实际可跑原始 token 与切换步骤见
`docs/token-plan/四档包模板.md` 第七节。

### 锚模型与跨模型倍率

`planmultiplier.go` 的 `CrossModelMultiplier`：锚模型倍率**恒 1:1**，
判定用 `BillingModelCanonical(model) == canonFlash`（**不是严格相等**——
deepseek-v4-flash 等 7 个别名是同一上游同一份价，严格相等会让同一模型两套扣法）。

倍率分母是**锚模型官方峰价** 0.0256/1.28/5.12（2026-12-06 起），
不是旧口径的虚拟售价 0.05/2.60/8.80，也不是「按量挂牌价的另一个别名」——
分子正是 `price_rules` 的挂牌价。详见「跨模型分项倍率」卡。
倍率不落库、从 `price_rules` 现算，改价自动生效。倍率可小于 1（挂牌价低于基准售价时），
**不得钳制**——钳制会让包与售价脱钩。

### 兼容与安全边界

- `HasParts()` 判三项额度全 0 = 历史包，回落旧单列口径。
- 分项包落库时 `token_limit` 写三项之和作为镜像（`mirrorLimit`）：单列有 20+ 处只读调用点，
  留 0 会被当成「不限量」而白送。
- 0 分项按「无额度」而非「不限量」：一次漏写就是无限免费输出。
- 不限量历史包在 `ConsumeParts` 内殿后（`partOrder`），**没动 `sortFIFO`**，
  所以 `ConsumeTier` 与 `Active()` 行为零变化。
- 扣减仍在事务内 `SELECT ... FOR UPDATE`，写入带分项上限条件，两道闸。

### 商品侧（未完成）

`products` 表与发货链路的分项列见 `product_parts.go` / `migrate_products_parts.go`。
若不补，新卖的包三项全 0 → 走历史包分支 → 分项功能对新买家不生效（行为等同改造前，不算错但不生效）。

> **2026-12-06 拆分**：`store_consume_parts_alloc.go` 加入口径分歧计数后到 239 行
> （死线 240），把**历史包的旧口径扣减**（`takeSingle` / `ratioDeduct` /
> `deductedOfSingle`）拆到 `store_consume_parts_single.go`。拆分依据是量纲：
> 那边是分项量，这边是旧口径计费 token，混在一起最容易「顺手抄取整规则」。

> **2026-12-06 再拆一层**：`store_consume_parts.go` 218 行，把**数据与算术**
> （`PartUsage` / `PartMultiplier` 两个类型 + `Sum` / `Normalize` / `Scaled` /
> `scalePart`）拆到 `part_usage.go`（80 行），原文件只剩 `ConsumeParts` 主事务
> （155 行）。判据是改动理由不同：改倍率口径动 `part_usage.go`，改并发与分配
> 动 `store_consume_parts.go`。导出符号名一个没改（`internal/app` 在调），
> `scalePart` 是私有函数，跟着 `Scaled` 走。

