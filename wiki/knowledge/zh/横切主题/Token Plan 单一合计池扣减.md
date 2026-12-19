---
kind: cross_cutting
name: Token Plan 单一合计池扣减
category: cross_cutting
scope:
    - 'internal/app/usergrant/**'
    - 'internal/app/planmultiplier*.go'
    - 'internal/app/migrate_grant_parts.go'
source_files:
    - internal/app/billing_uncovered.go
    - internal/app/planmultiplier_parts.go
    - internal/app/migrate_grant_parts.go
    - internal/app/usergrant/grant_parts.go
    - internal/app/usergrant/grant_parts_remain.go
    - internal/app/usergrant/grant_exhaust.go
    - internal/app/usergrant/grant_exhaust_count.go
    - internal/app/usergrant/grantset_agg.go
    - internal/app/usergrant/store_consume_parts.go
    - internal/app/usergrant/store_consume_parts_single.go
    - internal/app/usergrant/store_consume_parts_alloc.go
    - internal/app/usergrant/store_consume_parts_order.go
    - internal/app/usergrant/store_part2.go
    - internal/app/usergrant/part_usage.go
    - internal/app/partexhaust_policy.go
    - internal/app/partexhaust_count.go
    - internal/app/product_parts.go
    - internal/app/billing_unit.go
    - internal/app/billing_tokens.go
---

## Token Plan 单一合计池扣减（2026-12-07 定稿）

> **本卡原名「Token Plan 分项额度扣减」，2026-12-07 改名。**
> 名字变了不是口径微调，是**产品规则反转**：2026-12-06 上的「三项独立扣减」
> 已被需求方否决，24 个包全部改回单一合计池。下面先写现在怎么跑，再写
> 为什么推翻，最后写分项机制为什么还留在代码里。

### 现在怎么跑（一句话）

额度包只有一个 `token_limit`，扣的是 **token 总数**（输入含缓存命中 + 输出，
**缓存不打折**），**合计扣完才停**。三项额度列（`tokens_hit/miss/out`）
对 24 个在售包全是 0。

> **2026-12-07 当天内的第二次反转**：本卡上一版写的「扣的是计费 token
> （未命中 + 输出 + 缓存/10）」已作废。需求方定稿：
>
> 「我们所有的 token plan 或者额度包都是总的，不论你缓存命中未命中输出
>   是多少，总的反正加起来达到了就算用完了。然后 token plan 之所以会有
>   输出那些百分比，其实是为了方便做包，而不是一定是那样。」
>
> 也就是说 **基准成色（现行 92/7/1）只是做包时的成本估算参数，不是扣减规则**。
> 落实在两处：`tokenPlanCacheDivisor` 从 10 改成 **1**（`billing_tokens.go`），
> 以及 `planBillPerRaw()` 从 0.163 改成 **1**（`productquote.go`），
> 后者让入库的 `token_limit` 直接就是可用 token 数。
>
> 为什么必须一起改：只改扣减不改标定，等于把所有人的额度暗中除以 6.135
> （卡片写 1952 万，新口径下就真只有 1952 万可用，比原来少 6 倍）；
> 只改标定不改扣减，则卡上写 1.198 亿、实际扣得飞快。两者必须同时改，
> 存量数据由 `migrate_tokenunit.go` 一次性换算（见「启动迁移机制」卡）。

代码路径：

```
usergrant.Grant.HasParts() == false        ← 三项额度全 0 即判为单列包
  → ConsumeParts 内部 takeSingle（混合持有时）
    或 consumeTokenPlan 直接走 GrantConsumeTierResult（只有单列包时）
  → 扣减量统一来自 app.planBilledTokens(u, a, sourceID, model)   ← 2026-12-07 改
       └─ 三项各乘跨模型倍率后求和（缓存项不再除以 10）
  → Exhausted(): TokenUsed >= TokenLimit
```

判据在 `internal/app/usergrant/grant_parts.go:85`（`HasParts`），
用尽判定在 `internal/app/usergrant/grant_exhaust.go:163`（`Exhausted`）。
两者都**只看额度列、不看已用列**：已用列单独非 0 只是扣减中间态，
不能因此把一份单列包判成分项包。

### 为什么推翻三项独立扣减（需求方原话的理由）

2026-12-06 的口径是「命中/未命中/输出 三项各有上限，任一项用完即停」
（`PolicyAnyPart`）。它在纸面上安全（不会出现「某项为 0 却还放行」），
但在真实画像下会**把还很有余量的包停掉**：

- 重度缓存用户（命中率 96%+）最先耗尽的是**命中额度**，
  而此时未命中还剩约 52%、输出还剩约 3%；
- 用户看到的是「我明明还有一半额度，系统说用完了」。

这不是 bug，是三项不能互相顶替的必然结果——命中额度买不了输出。
只要三项独立，就一定会出现「某几项大量剩余却被停」。
产品决策因此反转：**不再拆三项，合计扣完才停**。

### 合计池也必须乘跨模型倍率（2026-12-07 修，资损级）

**单一合计池只合并了「三项的额度上限」，没有、也不该合并「三项的单价」。**
这两件事很容易被混为一谈，混掉的正是这个缺陷。

旧实现的单列分支是 `n := TokenPlanTokens(tokens)`——这个函数的签名里
**没有 model**。于是包额度按锚模型（deepseek-flash）标定、扣减也按锚模型扣，
用户调 deepseek-v4-pro（贵约 5 倍）与调 flash 扣的是同一个数，贵模型等于白送。
而 24 个在售包全部是合计池，等于**倍率对全部线上流量不生效**。

现在扣减量改由 `planBilledTokens`（`internal/app/billing_uncovered.go`）给出：

```
额度 token = miss × mult.Miss + out × mult.Out + hit × mult.Hit
```

公式与 `TokenPlanTokens` 完全同形，唯一差别是三项各带了倍率。
（2026-12-07 定稿前这里还有 `/ 10`，那是缓存折扣，已取消。）
「一个池子、合计扣完才停」的用户侧行为**一点没变**——变的只是每次往池子里
记多少。所以这条修复不需要动 `token_limit` 标定、不需要改 `Exhausted()`、
不需要迁移数据，它只影响「同一份用量记几分」。

#### 为什么必须逐项乘，不能乘一个平均倍率

三项单价差约 200 倍（2026-12-10 起峰价约为命中 0.032 / 未命中 1.60 /
输出 6.40；旧值 0.0256 / 1.28 / 5.12 已作废）。合计池只有一个
总量、**没有分项列可以事后纠正**，一旦在合成阶段取了平均倍率，
「本次全是输出」与「本次全是缓存命中」会扣成同一个数，而真实成本差 200 倍。
逐项乘再合成，是这个口径下唯一能保住「贵的多扣」的算法。

反过来，锚模型的三项倍率恒 1/1/1，公式退化成原 `TokenPlanTokens`，
**逐 token 相同**（`TestPlanBilledTokensAnchorUnchanged` 钉这条）。
这条不变式很重要：它保证这次修复对绝大多数流量是**零行为变化**，
出问题时影响面是可界定的。

#### 修之前为什么没被发现

合计池路径此前没有任何一条测试比较**两个不同模型**的扣减量。
现象上完全正常：包在扣、额度在减、没有报错。这正是「合计池看起来更简单」
带来的盲区——三项拆开时，用户会问「为什么我的命中额度掉这么快」，
而合计池只有一个数字，没人会去比两个模型的扣减量。

### token_limit 就是可用 token 数（2026-12-07 定稿，第三次口径调整）

```
入库额度 = 售价 ÷ (该版本 PlanBaseUnit × 包倍率 R) × 1e6
planBillPerRaw() = 1        ← 恒为 1，不再乘任何系数

# 2026-12-11 起：全峰基准 0.20561；R = 0.400/0.410/0.466/0.477
# 均衡版另有 0.15416（高级/最高）与 0.17879（初级/中级 Lite）
```

**这一段经历过三次口径**，记住结论即可，但要知道为什么反复：

| 版本 | 入库单位 | 后果 |
|---|---|---|
| 2026-12-06 前 | 原始 token | 扣减按计费 token → 卡片 6587 万、实际能跑 1074 万 |
| 2026-12-07 上午 | 计费 token（×0.163） | 数字对上了，但**它不是真的**：卡片写 1952 万，用户实际能跑 1.198 亿 |
| 2026-12-07 定稿 | **原始 token（×1）** | 卡片数字 = 可用 token 数 = 官方账单 prompt+completion |

第二版的问题不是「算错」，而是**量纲选了成本视角而不是用户视角**：
它让额度数字变成「按 93% 命中率折算后的等效成本」，而用户问的是
「我能用多少 token」。两者差 6.135 倍，用户拿官方账单永远对不上。

所以 `planBillPerRaw()` 现在恒返回 1（`internal/app/productquote.go`）。
它是展示层契约的一部分（前端读 `raw_per_bill`），保留是为了将来若再引入
折算时只有一处定义点。

### 两个量纲仍然不能混（本卡最重要的一条）

| 量 | 定义 | 用在哪 |
|---|---|---|
| `TokenPlanTokens` | 未命中 + 输出 + 缓存（= prompt + completion，**不打折**） | **锚模型口径**（合计池的退化形式） |
| `planBilledTokens` | 上式三项各乘跨模型倍率 | **所有单列包扣减**（2026-12-07 起） |
| `EquivalentTokens` | (hit×0.05 + miss×2.6 + out×8.8) / 0.316（金额加权） | **存量分项包扣减 + ratio 分母** |

前两个与第三个**仍然不是同一个量纲**，混用会错算额度：前者是 token 个数，
后者是按三项单价加权后的「钱」。改掉缓存折扣**没有**改变这一点——
取消的是 `TokenPlanTokens` 里的 `/10`，不是 `EquivalentTokens` 的加权。

> **注意：`EquivalentTokens` 的常数与标定基准是两个不同的数。**
> `usergrant` 包里的 `PartPriceHit/Miss/Out = 0.05/2.60/8.80` 与
> `PlanBasePrice = 0.316`（2026-12-07 随拆分比例 92/7/1 重定；此前 0.2905 对应 93/6/1，旧值 0.398 对应
> 90/8.5/1.5 口径）是**虚拟售价口径**，而包额度的标定基准是
> 官方峰价 `app.PlanBaseUnit`（**2026-12-10 起为 0.20561**；此处旧稿写过
> 0.1518/0.1644，均已作废，见「包倍率与额度标定」卡）。
> 0.316 与标定基准的比值只用于说明它们不是同一个数，不要再引用旧的 1.92 倍。
>
> 为什么可以不改：`EquivalentTokens` 只被用作**比值**——`total` 与
> `Deducted` 两边同乘一套常数、除以同一个 `PlanBasePrice`，常数整体缩放
> 会在 `Leftover = total - Deducted` 与 `ratio = Leftover/total` 里约掉。
> 它回答的是「三项按价值折算后的等价量」，不是「这个包值多少钱」。
> 真正决定「卖多少钱给多少量」的是 `app.PlanBaseUnit`。
> 但**不要**把 `PlanBasePrice`（0.316）当成「包基准价」引用——真正的标定基准是
> 真正的标定基准是 `PlanBaseUnit`（现行 0.20561），混用会直接算错额度。

### ratio 必须金额加权（资损级）

app 层 `settleUncoveredTokens` 用 `ratio = Leftover/total` 切金额
（`internal/app/billing_uncovered.go:46`）。若 total 用 token 个数和，
等于把最贵的输出按最便宜的命中权重收费：实测画像下只有输出未覆盖时，
token 个数口径 0.50%、金额加权 24.02%，**差 48 倍，少收 97.9% 应收款且不报错**。
所以 `planPartUnits` 用 `EquivalentTokens(u.Scaled(m))`
（`internal/app/planmultiplier_parts.go:103`）。

单列包路径上这个 ratio 的分母就是本次实际扣减量
（`planBilledTokens` 的返回值，`internal/app/billing_uncovered.go:144` 传的 `n`），
与分子同量纲，不存在这个问题——**但混合持有（单列包 + 存量分项包）时会走
分项路径，那条路上必须继续用金额加权**。

> **注意分母必须传 `n` 而不是重算一次 `TokenPlanTokens(u)`**：合计池接入
> 跨模型倍率后，两者只在锚模型下相等。若分母用未乘倍率的 `TokenPlanTokens`，
> 贵模型调用的 `ratio` 会大于 1（被钳到 1），未覆盖部分被整额转余额——
> 相当于把「额度包没覆盖」的用量按全额又收一遍钱。分子分母必须来自**同一次**
> 计算，这条在接入倍率之前写错也不会暴露，接入之后写错就是重复收费。

### 分项机制为什么还留在代码里

24 个在售包已改成单列，但代码一行没删，原因是**存量**：

- 已售出的分项包还在 `user_extra_grant_batches` 里，`HasParts()` 为真，
  必须继续按三项独立扣减，否则这些用户的额度会突然按另一种量纲重新折算；
- 混合持有（历史单列包 + 分项包）时 `ConsumeParts` 内部对「三项全 0 的批次」
  回落 `takeSingle`，两种包在同一次扣减里各按自己的口径记账。

所以本卡下面这些机制**不是死代码，是给存量包用的**：

- `mirrorLimit`（`internal/app/usergrant/store_part2.go:63`）：分项包落库时
  `token_limit` 写三项之和作为镜像。单列 TokenLimit 有 20+ 处只读调用点
  （展示、封顶、门禁），留 0 会被旧口径当成「不限量」而白送。
- 0 分项按「无额度」而非「不限量」：一次漏写就是无限免费输出。
- 不限量历史包在 `ConsumeParts` 内殿后（`partOrder`），**没动 `sortFIFO`**，
  所以 `ConsumeTier` 与 `Active()` 行为零变化。
- 扣减仍在事务内 `SELECT ... FOR UPDATE`，写入带分项上限条件，两道闸。

### 用尽判定策略对单列包不生效

`PolicyAnyPart` / `PolicyTotal`（见「额度包用尽口径」卡）只在
`HasParts()` 为真时参与判定；单列包一律走 `TokenUsed >= TokenLimit`。
24 个包改成单列之后，这个可运营开关**对新包完全不起作用**，
只剩存量分项包受影响——这也意味着「切换口径能多放行多少次」的计数
会随着分项包自然耗尽而趋于 0，不是统计坏了。

### 商品侧现状（2026-12-07）

`products` 表与发货链路的分项列（`product_parts.go` /
`migrate_products_parts.go`）保留但不再使用：24 个在售商品的
`tokens_hit/miss/out` 全为 0，`token_limit` 是唯一的额度来源。
后台建包仍可用「拆三项」按钮，但**拆了就等于回到分项口径**，
除非确实需要分项限制，否则不要拆。

> **2026-12-06 拆分记录（仍有效）**：`store_consume_parts_alloc.go` 加入
> 口径分歧计数后到 239 行（死线 240），把**历史包的旧口径扣减**
> （`takeSingle` / `ratioDeduct` / `deductedOfSingle`）拆到
> `store_consume_parts_single.go`。拆分依据是量纲：那边是分项量，
> 这边是旧口径计费 token，混在一起最容易「顺手抄取整规则」。
>
> `store_consume_parts.go` 218 行时把**数据与算术**（`PartUsage` /
> `PartMultiplier` 两个类型 + `Sum` / `Normalize` / `Scaled` /
> `scalePart`）拆到 `part_usage.go`（80 行），原文件只剩 `ConsumeParts`
> 主事务（155 行）。判据是改动理由不同：改倍率口径动 `part_usage.go`，
> 改并发与分配动 `store_consume_parts.go`。

## 复核记录
- 2026-12-12：核对 `internal/app/usergrant/grant_parts.go`（HasParts L85）、`grant_exhaust.go`（Exhausted L163）、`internal/app/billing_unit.go`（planBilledTokens L40）、`billing_tokens.go`（PlanTokens L137、TokenPlanTokens L192）、`billing_uncovered.go`、`productquote.go`（planBillPerRaw 恒 1）、`usergrant/store_consume_out.go`（ConsumeTierOutPeak L57）、`store_consume_parts.go`（ConsumePartsPeak L113）等 8 个源文件。「只看额度列、不看已用列」、「合计池逐项乘倍率（锚模型退化为 1/1/1）」、「token_limit 就是可用 token 数」等断言全部与代码一致。结论与代码一致，未改动。
- 2026-12-11：复核 `billing_tokens.go`——本卡结论仍成立（本回合改动：共享号优先 / 额度包参数可配）；参数类数值现为后台可配的出厂默认值，运行时以 `PlanParams` 快照为准。

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。
- 2026-12-07（看板双口径 + 残留清理）：管理端「今日各用户用量」恢复两个数——\`tok\`（prompt+completion，用户实际发了多少）与 \`billed\`（乘跨模型倍率后额度实扣多少）。全部调锚模型时两者相等（线上当前 100% deepseek-flash，实测 uid=3/22 完全一致）；调贵模型时 billed > tok。billed 读 \`usage_daily_model\` 逐模型取倍率（\`dashBilledByUser\`，internal/httpsrv/admindashboard_part2.go），因为 \`usage_daily\` 没有模型维度、还原不了倍率。同时清理了描述旧「缓存/10」口径的过时注释。
- 2026-12-07（定稿）：**取消缓存 1/10 折扣**。`tokenPlanCacheDivisor` 10→1、`planBillPerRaw()` 0.163→1、前端 `CACHE_DIV` 10→1；存量数据由 `migrate_tokenunit.go` 换算。本卡「现在怎么跑」「token_limit 标定」「两个量纲」三节按新口径重写。
- 2026-12-07：`internal/app/billing_tokens.go`（新增）/`billing_unit.go`/`planmultiplier_parts.go` —— 用量拆分与计费 token 合成收敛为 `SplitUsage`+`PlanTokens` 唯一实现（审查 #1），锚模型口径逐 token 不变（sweep 测试钉住）；本卡结论已按代码复核。
- 2026-12-11（倍率上调）：四档 R 由 0.24444444/0.37555556/0.56888889/0.80 上调为 0.400/0.410/0.466/0.477；本卡数值已按新 R 重算。

## 2026-12-08 补充：峰时上限（第二道成本闸）

合计池路径新增 `ConsumeTierOutPeak`；分项路径新增 `ConsumePartsPeak`。
两者都保留原签名（内部转调），所以 20+ 处既有调用点无需改动。

峰时上限只对备注标了「峰谷各半版」的包生效：峰时最多贡献本份额度的一半，
谷时不受额外限制，总量仍受 `token_limit` 约束。`token_used_peak` 与额度
**同事务**记账，否则崩溃在中间会让上限被无限次重置且无日志可查。

夹到 0 时本批跳过而不是拒绝请求——「额度耗尽不阻断请求」的口径不变。
