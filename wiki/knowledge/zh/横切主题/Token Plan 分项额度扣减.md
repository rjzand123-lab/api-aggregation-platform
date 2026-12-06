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
    - internal/app/planmultiplier_parts.go
    - internal/app/usergrant/grant_parts.go
    - internal/app/usergrant/grant_parts_remain.go
    - internal/app/usergrant/grant_exhaust.go
    - internal/app/usergrant/grantset_agg.go
    - internal/app/usergrant/store_consume_parts.go
    - internal/app/usergrant/store_consume_parts_alloc.go
    - internal/app/usergrant/store_consume_parts_order.go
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

### 用尽判定可切换（产品取舍）

`grant_exhaust.go` 的 `PartExhaustPolicy`，包级开关，默认 `PolicyAnyPart`：

- `PolicyAnyPart`（默认）：三项任一项满即算用尽。安全（不会出现分项为 0 却放行），
  但偏科用户极早停摆——纯输出用户只能用到名义额度的 **1.5%**。
- `PolicyTotal`：三项折算等价总量，总量扣完才算。友好，但有「输出额度为 0 却仍放行」的窗口。

各画像下 10 元初级包实际可跑原始 token 见 `docs/token-plan/四档包模板.md` 第七节。

### 锚模型与跨模型倍率

`planmultiplier.go` 的 `CrossModelMultiplier`：锚模型倍率**恒 1:1**，
判定用 `BillingModelCanonical(model) == canonFlash`（**不是严格相等**——
deepseek-v4-flash 等 7 个别名是同一上游同一份价，严格相等会让同一模型两套扣法）。

倍率分母恒为 Plan 分项售价 0.05/2.60/8.80，**不是** `price_rules` 的按量挂牌价。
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
