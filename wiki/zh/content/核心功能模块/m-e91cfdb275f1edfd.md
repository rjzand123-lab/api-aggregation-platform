# `internal/app/usergrant · 1`

<cite>
**本文引用的文件**

- [grant.go](file://internal/app/usergrant/grant.go)
- [grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go)
- [grant_exhaust_count.go](file://internal/app/usergrant/grant_exhaust_count.go)
- [grant_parts.go](file://internal/app/usergrant/grant_parts.go)
- [grant_parts_remain.go](file://internal/app/usergrant/grant_parts_remain.go)
- [grant_pause.go](file://internal/app/usergrant/grant_pause.go)
</cite>

## 目录
1. [简介](#简介)
2. [核心组件](#核心组件)
3. [架构总览](#架构总览)
4. [详细分析](#详细分析)
5. [依赖分析](#依赖分析)
6. [性能考虑](#性能考虑)
7. [结论](#结论)

## 简介

`internal/app/usergrant · 1` 覆盖 9 个文件，共 1236 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 9 个。图谱记录了 50 个符号定义和 99 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [grant.go](file://internal/app/usergrant/grant.go)、[grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go)、[grant_exhaust_count.go](file://internal/app/usergrant/grant_exhaust_count.go)

## 核心组件

### 文件自述（首行摘录）

- [grant.go L1](file://internal/app/usergrant/grant.go#L1) · `Package usergrant 用户「额外额度」——把某个用户临时提升到更高档位并给出 token 用量封顶。`
- [grant_exhaust.go L1](file://internal/app/usergrant/grant_exhaust.go#L1) · `分项包的「用尽」判定口径（2026-12-06）。`
- [grant_exhaust_count.go L1](file://internal/app/usergrant/grant_exhaust_count.go#L1) · `「切换口径能多放行多少」的判定（2026-12-06）。`
- [grant_parts.go L1](file://internal/app/usergrant/grant_parts.go#L1) · `分项额度的判定方法（2026-12-06 从 grant.go 拆出）。`
- [grant_parts_remain.go L1](file://internal/app/usergrant/grant_parts_remain.go#L1) · `分项额度的判定口径：不限量与剩余量（2026-12-06 从 grant_parts.go 拆出）。`
- [grant_pause.go L1](file://internal/app/usergrant/grant_pause.go#L1) · `额度包的「异常输出」防护：可疑留证 + 自动暂停（2026-12-07）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [grant.go](file://internal/app/usergrant/grant.go) | go · 153 | `DeductModeName` [grant.go L29](file://internal/app/usergrant/grant.go#L29)、`NormalizeDeductMode` [grant.go L42](file://internal/app/usergrant/grant.go#L42)、`RateFactor` [grant.go L52](file://internal/app/usergrant/grant.go#L52)、`IsPaid` [grant.go L110](file://internal/app/usergrant/grant.go#L110) |
| [grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go) | go · 186 | `CurrentPartExhaustPolicy` [grant_exhaust.go L93](file://internal/app/usergrant/grant_exhaust.go#L93)、`SetPartExhaustPolicy` [grant_exhaust.go L101](file://internal/app/usergrant/grant_exhaust.go#L101)、`ParsePartExhaustPolicy` [grant_exhaust.go L113](file://internal/app/usergrant/grant_exhaust.go#L113)、`PolicyName` [grant_exhaust.go L124](file://internal/app/usergrant/grant_exhaust.go#L124) |
| [grant_exhaust_count.go](file://internal/app/usergrant/grant_exhaust_count.go) | go · 60 | `partAnyFullTotalLeft` [grant_exhaust_count.go L36](file://internal/app/usergrant/grant_exhaust_count.go#L36)、`PartPolicyDivergence` [grant_exhaust_count.go L58](file://internal/app/usergrant/grant_exhaust_count.go#L58) |
| [grant_exhaust_count_test.go](file://internal/app/usergrant/grant_exhaust_count_test.go)（测试） | go · 135 | `TestDivergenceNotReportedBeforeOutExhausted` [grant_exhaust_count_test.go L22](file://internal/app/usergrant/grant_exhaust_count_test.go#L22)、`TestDivergenceReportedWhenOutExhaustedThisCall` [grant_exhaust_count_test.go L45](file://internal/app/usergrant/grant_exhaust_count_test.go#L45)、`TestDivergenceNotReportedForLegacyBatch` [grant_exhaust_count_test.go L68](file://internal/app/usergrant/grant_exhaust_count_test.go#L68)、`TestDivergenceUnderTotalPolicyNotCounted` [grant_exhaust_count_test.go L86](file://internal/app/usergrant/grant_exhaust_count_test.go#L86) |
| [grant_exhaust_test.go](file://internal/app/usergrant/grant_exhaust_test.go)（测试） | go · 135 | `primaryPack` [grant_exhaust_test.go L23](file://internal/app/usergrant/grant_exhaust_test.go#L23)、`usePolicy` [grant_exhaust_test.go L31](file://internal/app/usergrant/grant_exhaust_test.go#L31)、`TestExhaustAnyPartStopsOnOutOnlyUser` [grant_exhaust_test.go L42](file://internal/app/usergrant/grant_exhaust_test.go#L42)、`TestExhaustTotalKeepsOutOnlyUserRunning` [grant_exhaust_test.go L63](file://internal/app/usergrant/grant_exhaust_test.go#L63) |
| [grant_parts.go](file://internal/app/usergrant/grant_parts.go) | go · 190 | `HasParts` [grant_parts.go L85](file://internal/app/usergrant/grant_parts.go#L85)、`PartLimit` [grant_parts.go L93](file://internal/app/usergrant/grant_parts.go#L93)、`PartUsed` [grant_parts.go L101](file://internal/app/usergrant/grant_parts.go#L101)、`PartRemain` [grant_parts.go L112](file://internal/app/usergrant/grant_parts.go#L112) |
| [grant_parts_remain.go](file://internal/app/usergrant/grant_parts_remain.go) | go · 58 | `Unlimited` [grant_parts_remain.go L20](file://internal/app/usergrant/grant_parts_remain.go#L20)、`RemainingTokens` [grant_parts_remain.go L46](file://internal/app/usergrant/grant_parts_remain.go#L46) |
| [grant_parts_test.go](file://internal/app/usergrant/grant_parts_test.go)（测试） | go · 139 | `TestPartsGrantNeverUnlimited` [grant_parts_test.go L24](file://internal/app/usergrant/grant_parts_test.go#L24)、`TestPartsGrantExhaustedWhenAnyPartFull` [grant_parts_test.go L46](file://internal/app/usergrant/grant_parts_test.go#L46)、`TestPartsGrantZeroPartCountsAsNoQuota` [grant_parts_test.go L63](file://internal/app/usergrant/grant_parts_test.go#L63)、`TestLegacyGrantBehaviourUnchanged` [grant_parts_test.go L74](file://internal/app/usergrant/grant_parts_test.go#L74) |
| [grant_pause.go](file://internal/app/usergrant/grant_pause.go) | go · 180 | `pauseBase` [grant_pause.go L69](file://internal/app/usergrant/grant_pause.go#L69)、`OutputGuard` [grant_pause.go L83](file://internal/app/usergrant/grant_pause.go#L83)、`guardPause` [grant_pause.go L113](file://internal/app/usergrant/grant_pause.go#L113)、`ResumeBatch` [grant_pause.go L166](file://internal/app/usergrant/grant_pause.go#L166) |


**章节来源** [grant.go L1](file://internal/app/usergrant/grant.go#L1)、[grant_exhaust.go L1](file://internal/app/usergrant/grant_exhaust.go#L1)、[grant_exhaust_count.go L1](file://internal/app/usergrant/grant_exhaust_count.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["IsPaid · grant.go L110"]
 N2["NormalizeGrantKind · grantset_tier.go L64"]
 N1 -->|L111| N2
 N3["EffectiveTierMask · grant.go L116"]
 N4["Exhausted · grant_exhaust.go L163"]
 N3 -->|L117| N4
 N5["PriceFactor · grant.go L141"]
 N6["RateFactor · grant.go L52"]
 N5 -->|L149| N6
 N7["partExhaustAny · grant_exhaust.go L135"]
 N8["PartRemain · grant_parts.go L112"]
 N7 -->|L139| N8
 N9["partExhaustTotal · grant_exhaust.go L144"]
 N10["partTotalRemain · grant_exhaust.go L184"]
 N9 -->|L148| N10
 N11["HasParts · grant_parts.go L85"]
 N4 -->|L167| N11
 N12["EquivalentTokens · grant_parts.go L187"]
 N10 -->|L185| N12
 N13["PartPolicyDivergence · grant_exhaust_count.go L58"]
 N14["partAnyFullTotalLeft · grant_exhaust_count.go L36"]
 N13 -->|L59| N14
```

**图表来源** [grant.go L111](file://internal/app/usergrant/grant.go#L111)、[grant.go L117](file://internal/app/usergrant/grant.go#L117)、[grant.go L149](file://internal/app/usergrant/grant.go#L149)、[grant_exhaust.go L139](file://internal/app/usergrant/grant_exhaust.go#L139)、[grant_exhaust.go L148](file://internal/app/usergrant/grant_exhaust.go#L148)、[grant_exhaust.go L167](file://internal/app/usergrant/grant_exhaust.go#L167)、[grant_exhaust.go L185](file://internal/app/usergrant/grant_exhaust.go#L185)、[grant_exhaust_count.go L59](file://internal/app/usergrant/grant_exhaust_count.go#L59)


**章节来源** [grant.go L111](file://internal/app/usergrant/grant.go#L111)、[grant_exhaust.go L139](file://internal/app/usergrant/grant_exhaust.go#L139)、[grant_exhaust_count.go L59](file://internal/app/usergrant/grant_exhaust_count.go#L59)

## 详细分析

从本组文件可追踪到 4 个其他分组，另有 103 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `EffectiveTierMask` 到 `EquivalentTokens`

1. `EffectiveTierMask` [grant.go L116](file://internal/app/usergrant/grant.go#L116)。接收者 `*Grant`。签名 `func(baseMask int, expired bool) int`。调用见 `g.Exhausted()`。局部判断 `g == nil || !g.Enabled || expired || g.Exhausted()`，成立时执行 `return baseMask` [grant.go L118](file://internal/app/usergrant/grant.go#L118)。
2. `Exhausted` [grant_exhaust.go L163](file://internal/app/usergrant/grant_exhaust.go#L163)。接收者 `*Grant`。签名 `func() bool`。调用位于 `CurrentPartExhaustPolicy() == PolicyTotal` 成立的分支 [grant_exhaust.go L168](file://internal/app/usergrant/grant_exhaust.go#L168)。调用见 `return g.partExhaustTotal()`。局部判断 `g == nil` [grant_exhaust.go L164](file://internal/app/usergrant/grant_exhaust.go#L164)，成立时执行 `return true` [grant_exhaust.go L165](file://internal/app/usergrant/grant_exhaust.go#L165)。
3. `partExhaustTotal` [grant_exhaust.go L144](file://internal/app/usergrant/grant_exhaust.go#L144)。接收者 `*Grant`。签名 `func() bool`。调用见 `return g.partTotalRemain() <= 0`。局部判断 `g == nil` [grant_exhaust.go L145](file://internal/app/usergrant/grant_exhaust.go#L145)，成立时执行 `return true` [grant_exhaust.go L146](file://internal/app/usergrant/grant_exhaust.go#L146)。
4. `partTotalRemain` [grant_exhaust.go L184](file://internal/app/usergrant/grant_exhaust.go#L184)。接收者 `*Grant`。签名 `func() int64`。调用见 `return EquivalentTokens(g.PartRemain())`。
5. `EquivalentTokens` [grant_parts.go L187](file://internal/app/usergrant/grant_parts.go#L187)。签名 `func(u PartUsage) int64`。末尾为 `return int64(math.Round(v / PlanBasePrice))` [grant_parts.go L189](file://internal/app/usergrant/grant_parts.go#L189)。
- **变更影响** 若调整 `EquivalentTokens`，还需检查 `partAnyFullTotalLeft` 在 [grant_exhaust_count.go L45](file://internal/app/usergrant/grant_exhaust_count.go#L45) 的调用。

```mermaid
flowchart TD
 F0["EffectiveTierMask · grant.go L116"]
 F0 -->|调用 L117| F1["Exhausted · grant_exhaust.go L163"]
 F1 -->|调用 L169| F2["partExhaustTotal · grant_exhaust.go L144"]
 F2 -->|调用 L148| F3["partTotalRemain · grant_exhaust.go L184"]
 F3 -->|调用 L185| F4["EquivalentTokens · grant_parts.go L187"]
```

**图表来源** [grant.go L117](file://internal/app/usergrant/grant.go#L117)、[grant_exhaust.go L169](file://internal/app/usergrant/grant_exhaust.go#L169)、[grant_exhaust.go L148](file://internal/app/usergrant/grant_exhaust.go#L148)、[grant_exhaust.go L185](file://internal/app/usergrant/grant_exhaust.go#L185)

- E1 · `IsPaid` 在 [grant.go L111](file://internal/app/usergrant/grant.go#L111) 调用 `NormalizeGrantKind`，目标定义见 [grantset_tier.go L64](file://internal/app/usergrant/grantset_tier.go#L64)。
- E2 · `EffectiveTierMask` 在 [grant.go L117](file://internal/app/usergrant/grant.go#L117) 调用 `Exhausted`，目标定义见 [grant_exhaust.go L163](file://internal/app/usergrant/grant_exhaust.go#L163)。
- E3 · `PriceFactor` 在 [grant.go L149](file://internal/app/usergrant/grant.go#L149) 调用 `RateFactor`，目标定义见 [grant.go L52](file://internal/app/usergrant/grant.go#L52)。
- E4 · `partExhaustAny` 在 [grant_exhaust.go L139](file://internal/app/usergrant/grant_exhaust.go#L139) 调用 `PartRemain`，目标定义见 [grant_parts.go L112](file://internal/app/usergrant/grant_parts.go#L112)。
- E5 · `partExhaustTotal` 在 [grant_exhaust.go L148](file://internal/app/usergrant/grant_exhaust.go#L148) 调用 `partTotalRemain`，目标定义见 [grant_exhaust.go L184](file://internal/app/usergrant/grant_exhaust.go#L184)。
- E6 · `Exhausted` 在 [grant_exhaust.go L167](file://internal/app/usergrant/grant_exhaust.go#L167) 调用 `HasParts`，目标定义见 [grant_parts.go L85](file://internal/app/usergrant/grant_parts.go#L85)。
- E7 · `partTotalRemain` 在 [grant_exhaust.go L185](file://internal/app/usergrant/grant_exhaust.go#L185) 调用 `EquivalentTokens`，目标定义见 [grant_parts.go L187](file://internal/app/usergrant/grant_parts.go#L187)。
- E8 · `PartPolicyDivergence` 在 [grant_exhaust_count.go L59](file://internal/app/usergrant/grant_exhaust_count.go#L59) 调用 `partAnyFullTotalLeft`，目标定义见 [grant_exhaust_count.go L36](file://internal/app/usergrant/grant_exhaust_count.go#L36)。
- E9 · `PartRemain` 在 [grant_parts.go L116](file://internal/app/usergrant/grant_parts.go#L116) 调用 `PartLimit`，目标定义见 [grant_parts.go L93](file://internal/app/usergrant/grant_parts.go#L93)。
- E10 · `RemainingTokens` 在 [grant_parts_remain.go L57](file://internal/app/usergrant/grant_parts_remain.go#L57) 调用 `clampRemain`，目标定义见 [grant_parts.go L125](file://internal/app/usergrant/grant_parts.go#L125)。
- E11 · `OutputGuard` 在 [grant_pause.go L84](file://internal/app/usergrant/grant_pause.go#L84) 调用 `pauseBase`，目标定义见 [grant_pause.go L69](file://internal/app/usergrant/grant_pause.go#L69)。
- E12 · `guardPause` 在 [grant_pause.go L117](file://internal/app/usergrant/grant_pause.go#L117) 调用 `OutputGuard`，目标定义见 [grant_pause.go L83](file://internal/app/usergrant/grant_pause.go#L83)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `EffectiveTierMask` 在 [grant.go L117](file://internal/app/usergrant/grant.go#L117) 判断 `g == nil || !g.Enabled || expired || g.Exhausted()`。该分支执行 `return baseMask`，见 [grant.go L118](file://internal/app/usergrant/grant.go#L118)。
- `partExhaustAny` 在 [grant_exhaust.go L136](file://internal/app/usergrant/grant_exhaust.go#L136) 判断 `g == nil`。该分支执行 `return true`，见 [grant_exhaust.go L137](file://internal/app/usergrant/grant_exhaust.go#L137)。
- `partAnyFullTotalLeft` 在 [grant_exhaust_count.go L37](file://internal/app/usergrant/grant_exhaust_count.go#L37) 判断 `g == nil || !g.HasParts()`。该分支执行 `return false`，见 [grant_exhaust_count.go L38](file://internal/app/usergrant/grant_exhaust_count.go#L38)。
- `HasParts` 在 [grant_parts.go L86](file://internal/app/usergrant/grant_parts.go#L86) 判断 `g == nil`。该分支执行 `return false`，见 [grant_parts.go L87](file://internal/app/usergrant/grant_parts.go#L87)。
- `Unlimited` 在 [grant_parts_remain.go L21](file://internal/app/usergrant/grant_parts_remain.go#L21) 判断 `g == nil`。该分支执行 `return false`，见 [grant_parts_remain.go L22](file://internal/app/usergrant/grant_parts_remain.go#L22)。
- `pauseBase` 在 [grant_pause.go L70](file://internal/app/usergrant/grant_pause.go#L70) 判断 `g == nil || g.TokenLimit <= 0`。该分支执行 `return 0`，见 [grant_pause.go L71](file://internal/app/usergrant/grant_pause.go#L71)。
- `GrantsExtraTier` 在 [grant.go L128](file://internal/app/usergrant/grant.go#L128) 判断 `tier < 0 || tier > 3`。该分支执行 `return false`，见 [grant.go L129](file://internal/app/usergrant/grant.go#L129)。
- `partExhaustTotal` 在 [grant_exhaust.go L145](file://internal/app/usergrant/grant_exhaust.go#L145) 判断 `g == nil`。该分支执行 `return true`，见 [grant_exhaust.go L146](file://internal/app/usergrant/grant_exhaust.go#L146)。
- `partAnyFullTotalLeft` 在 [grant_exhaust_count.go L41](file://internal/app/usergrant/grant_exhaust_count.go#L41) 判断 `rem.Hit > 0 && rem.Miss > 0 && rem.Out > 0`。该分支执行 `return false`，见 [grant_exhaust_count.go L42](file://internal/app/usergrant/grant_exhaust_count.go#L42)。
- `clampRemain` 在 [grant_parts.go L126](file://internal/app/usergrant/grant_parts.go#L126) 判断 `limit <= 0`。该分支执行 `return 0`，见 [grant_parts.go L127](file://internal/app/usergrant/grant_parts.go#L127)。
- `Unlimited` 在 [grant_parts_remain.go L24](file://internal/app/usergrant/grant_parts_remain.go#L24) 判断 `g.HasParts()`。该分支执行 `return false`，见 [grant_parts_remain.go L25](file://internal/app/usergrant/grant_parts_remain.go#L25)。
- `OutputGuard` 在 [grant_pause.go L85](file://internal/app/usergrant/grant_pause.go#L85) 判断 `base <= 0`。该分支执行 `return 0, false, false`，见 [grant_pause.go L86](file://internal/app/usergrant/grant_pause.go#L86)。


**章节来源** [grant.go L116](file://internal/app/usergrant/grant.go#L116)、[grant_exhaust.go L163](file://internal/app/usergrant/grant_exhaust.go#L163)、[grant_parts.go L187](file://internal/app/usergrant/grant_parts.go#L187)

## 依赖分析

实际读到 6 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `aiapigo/internal/mydb` — [grant_pause.go](file://internal/app/usergrant/grant_pause.go)
- `math` — [grant_parts.go](file://internal/app/usergrant/grant_parts.go)
- `strings` — [grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go)
- `sync/atomic` — [grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go)
- `testing` — [grant_exhaust_count_test.go](file://internal/app/usergrant/grant_exhaust_count_test.go)
- `time` — [grant_parts_test.go](file://internal/app/usergrant/grant_parts_test.go)

### 来自其他分组的调用

- I1 · `FreeDailySummary` 在 [freedaily_issue.go L85](file://internal/app/freedaily_issue.go#L85) 调用 `RemainingTokens`，目标定义见 [grant_parts_remain.go L46](file://internal/app/usergrant/grant_parts_remain.go#L46)。
- I2 · `GrantPriceFactor` 在 [grantbridge.go L133](file://internal/app/grantbridge.go#L133) 调用 `PriceFactor`，目标定义见 [grant.go L141](file://internal/app/usergrant/grant.go#L141)。
- I3 · `GrantResumeBatch` 在 [grantbridge_consume.go L91](file://internal/app/grantbridge_consume.go#L91) 调用 `ResumeBatch`，目标定义见 [grant_pause.go L166](file://internal/app/usergrant/grant_pause.go#L166)。
- I4 · `UsedExtraTier` 在 [grantbridge_consume.go L145](file://internal/app/grantbridge_consume.go#L145) 调用 `GrantsExtraTier`，目标定义见 [grant.go L127](file://internal/app/usergrant/grant.go#L127)。
- I5 · `UsedExtraTier` 在 [grantbridge_consume.go L155](file://internal/app/grantbridge_consume.go#L155) 调用 `GrantsExtraTier`，目标定义见 [grant.go L127](file://internal/app/usergrant/grant.go#L127)。
- I6 · `PartExhaustStats` 在 [partexhaust_count.go L162](file://internal/app/partexhaust_count.go#L162) 调用 `PolicyName`，目标定义见 [grant_exhaust.go L124](file://internal/app/usergrant/grant_exhaust.go#L124)。


**章节来源** [grant_pause.go](file://internal/app/usergrant/grant_pause.go)、[grant_parts.go](file://internal/app/usergrant/grant_parts.go)、[grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go)

## 性能考虑

在本范围发出的调用边中，`Exhausted` 被指向 13 次，定义见 [grant_exhaust.go L163](file://internal/app/usergrant/grant_exhaust.go#L163)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [grant_exhaust.go L163](file://internal/app/usergrant/grant_exhaust.go#L163)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [grant.go](file://internal/app/usergrant/grant.go)、[grant_exhaust.go](file://internal/app/usergrant/grant_exhaust.go)、[grant_exhaust_count.go](file://internal/app/usergrant/grant_exhaust_count.go)
