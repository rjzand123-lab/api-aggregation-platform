# `internal/app · 59`

<cite>
**本文引用的文件**

- [think_form.go](file://internal/app/think_form.go)
- [thinkctx.go](file://internal/app/thinkctx.go)
- [thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)
- [thinking_cap_persist.go](file://internal/app/thinking_cap_persist.go)
- [thinking_intent.go](file://internal/app/thinking_intent.go)
- [thinking_probe.go](file://internal/app/thinking_probe.go)
- [thinking_probe_effort.go](file://internal/app/thinking_probe_effort.go)
- [thinking_render.go](file://internal/app/thinking_render.go)
- [tickets.go](file://internal/app/tickets.go)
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

`internal/app · 59` 覆盖 12 个文件，共 1381 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 12 个。图谱记录了 49 个符号定义和 109 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [think_form.go](file://internal/app/think_form.go)、[thinkctx.go](file://internal/app/thinkctx.go)、[thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)

## 核心组件

### 文件自述（首行摘录）

- [think_form.go L1](file://internal/app/think_form.go#L1) · `思考字段形态（上游用哪种字段表达「思考」）`
- [thinking_cap_persist.go L1](file://internal/app/thinking_cap_persist.go#L1) · `思考档位的「记忆库」：实测学到的结论落库，永久生效。`
- [thinking_intent.go L1](file://internal/app/thinking_intent.go#L1) · `思考意图（thinking intent）的统一语义层：客户端 N 种表达 → 唯一意图 → 上游 M 种表达。`
- [thinking_probe.go L1](file://internal/app/thinking_probe.go#L1) · `上游思考能力探测`
- [thinking_probe_effort.go L1](file://internal/app/thinking_probe_effort.go#L1) · `思考档位逐档实测：哨兵拒绝法 + 枚举扫描（原因见提交说明与知识库）。`
- [thinking_render.go L1](file://internal/app/thinking_render.go#L1) · `思考意图 → 上游字段的翻译层`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [think_form.go](file://internal/app/think_form.go) | go · 76 | `DetectFormFromBody` [think_form.go L26](file://internal/app/think_form.go#L26) |
| [thinkctx.go](file://internal/app/thinkctx.go) | go · 33 | `SetThinkPolicy` [thinkctx.go L8](file://internal/app/thinkctx.go#L8)、`ThinkPolicyFor` [thinkctx.go L19](file://internal/app/thinkctx.go#L19)、`StripThinkPolicy` [thinkctx.go L29](file://internal/app/thinkctx.go#L29) |
| [thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go) | go · 113 | `thinkProbeCacheKey` [thinking_cap_cache.go L13](file://internal/app/thinking_cap_cache.go#L13)、`CachedThinkCapability` [thinking_cap_cache.go L30](file://internal/app/thinking_cap_cache.go#L30)、`SaveThinkCapability` [thinking_cap_cache.go L69](file://internal/app/thinking_cap_cache.go#L69)、`ResolveThinkCapability` [thinking_cap_cache.go L96](file://internal/app/thinking_cap_cache.go#L96) |
| [thinking_cap_memory_test.go](file://internal/app/thinking_cap_memory_test.go)（测试） | go · 52 | `TestEffortJSONCarriesLearned` [thinking_cap_memory_test.go L10](file://internal/app/thinking_cap_memory_test.go#L10)、`TestLearnedEffortNeverExpires` [thinking_cap_memory_test.go L33](file://internal/app/thinking_cap_memory_test.go#L33) |
| [thinking_cap_persist.go](file://internal/app/thinking_cap_persist.go) | go · 87 | `persistEffortJSON` [thinking_cap_persist.go L14](file://internal/app/thinking_cap_persist.go#L14)、`sameEffortOptions` [thinking_cap_persist.go L61](file://internal/app/thinking_cap_persist.go#L61)、`boolPtrEqual` [thinking_cap_persist.go L82](file://internal/app/thinking_cap_persist.go#L82) |
| [thinking_intent.go](file://internal/app/thinking_intent.go) | go · 151 | `IsZero` [thinking_intent.go L12](file://internal/app/thinking_intent.go#L12)、`effortFromString` [thinking_intent.go L17](file://internal/app/thinking_intent.go#L17)、`ParseClientIntent` [thinking_intent.go L42](file://internal/app/thinking_intent.go#L42)、`clientEffortLevel` [thinking_intent.go L129](file://internal/app/thinking_intent.go#L129) |
| [thinking_intent_effort_test.go](file://internal/app/thinking_intent_effort_test.go)（测试） | go · 51 | `TestParseIntentKeepsEffortAlongsideThinkingType` [thinking_intent_effort_test.go L8](file://internal/app/thinking_intent_effort_test.go#L8)、`TestThinkingRenderKeepsRequestedLevel` [thinking_intent_effort_test.go L39](file://internal/app/thinking_intent_effort_test.go#L39) |
| [thinking_probe.go](file://internal/app/thinking_probe.go) | go · 195 | `ProbeThinkCapability` [thinking_probe.go L47](file://internal/app/thinking_probe.go#L47)、`probeHeaders` [thinking_probe.go L120](file://internal/app/thinking_probe.go#L120)、`thinkProbeOnce` [thinking_probe.go L132](file://internal/app/thinking_probe.go#L132)、`thinkProbeSawReasoning` [thinking_probe.go L147](file://internal/app/thinking_probe.go#L147) |
| [thinking_probe_effort.go](file://internal/app/thinking_probe_effort.go) | go · 121 | `probeEffortSet` [thinking_probe_effort.go L16](file://internal/app/thinking_probe_effort.go#L16)、`probeEffortValidating` [thinking_probe_effort.go L45](file://internal/app/thinking_probe_effort.go#L45)、`effortProbeAccepted` [thinking_probe_effort.go L65](file://internal/app/thinking_probe_effort.go#L65)、`effortProbeFormHasLevel` [thinking_probe_effort.go L72](file://internal/app/thinking_probe_effort.go#L72) |
| [thinking_render.go](file://internal/app/thinking_render.go) | go · 123 | `Known` [thinking_render.go L30](file://internal/app/thinking_render.go#L30)、`Unsupported` [thinking_render.go L36](file://internal/app/thinking_render.go#L36)、`clearThinkFields` [thinking_render.go L66](file://internal/app/thinking_render.go#L66)、`renderOff` [thinking_render.go L84](file://internal/app/thinking_render.go#L84) |
| [tickets.go](file://internal/app/tickets.go) | go · 232 | `TicketCreate` [tickets.go L38](file://internal/app/tickets.go#L38)、`TicketListByUser` [tickets.go L73](file://internal/app/tickets.go#L73)、`TicketListAll` [tickets.go L94](file://internal/app/tickets.go#L94)、`ticketRow` [tickets.go L125](file://internal/app/tickets.go#L125) |
| [tier_effective_test.go](file://internal/app/tier_effective_test.go)（测试） | go · 147 | `effectiveMask` [tier_effective_test.go L20](file://internal/app/tier_effective_test.go#L20)、`intPtr` [tier_effective_test.go L32](file://internal/app/tier_effective_test.go#L32)、`TestEffectiveTierMask` [tier_effective_test.go L34](file://internal/app/tier_effective_test.go#L34)、`TestExtraOnlyTierMask` [tier_effective_test.go L95](file://internal/app/tier_effective_test.go#L95) |


**章节来源** [think_form.go L1](file://internal/app/think_form.go#L1)、[thinking_cap_persist.go L1](file://internal/app/thinking_cap_persist.go#L1)、[thinking_intent.go L1](file://internal/app/thinking_intent.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["thinkProbeCacheKey · thinking_cap_cache.go L13"]
 N2["Itoa · numberutil.go L88"]
 N1 -->|L14| N2
 N3["CachedThinkCapability · thinking_cap_cache.go L30"]
 N3 -->|L41| N1
 N4["SaveThinkCapability · thinking_cap_cache.go L69"]
 N5["Known · thinking_render.go L30"]
 N4 -->|L70| N5
 N6["ResolveThinkCapability · thinking_cap_cache.go L96"]
 N7["SourceRequestModelName · model_alias.go L120"]
 N6 -->|L100| N7
 N8["persistEffortJSON · thinking_cap_persist.go L14"]
 N9["ModelMetaAll · modelmeta.go L38"]
 N8 -->|L24| N9
 N10["ParseClientIntent · thinking_intent.go L42"]
 N11["intOf · tiers.go L132"]
 N10 -->|L56| N11
 N12["clientEffortLevel · thinking_intent.go L129"]
 N13["effortFromString · thinking_intent.go L17"]
 N12 -->|L131| N13
 N14["ProbeThinkCapability · thinking_probe.go L47"]
 N15["probeKey · probe.go L74"]
 N14 -->|L48| N15
```

**图表来源** [thinking_cap_cache.go L14](file://internal/app/thinking_cap_cache.go#L14)、[thinking_cap_cache.go L41](file://internal/app/thinking_cap_cache.go#L41)、[thinking_cap_cache.go L70](file://internal/app/thinking_cap_cache.go#L70)、[thinking_cap_cache.go L100](file://internal/app/thinking_cap_cache.go#L100)、[thinking_cap_persist.go L24](file://internal/app/thinking_cap_persist.go#L24)、[thinking_intent.go L56](file://internal/app/thinking_intent.go#L56)、[thinking_intent.go L131](file://internal/app/thinking_intent.go#L131)、[thinking_probe.go L48](file://internal/app/thinking_probe.go#L48)


**章节来源** [thinking_cap_cache.go L14](file://internal/app/thinking_cap_cache.go#L14)、[thinking_cap_persist.go L24](file://internal/app/thinking_cap_persist.go#L24)、[thinking_intent.go L56](file://internal/app/thinking_intent.go#L56)

## 详细分析

从本组文件可追踪到 14 个其他分组，另有 94 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `ProbeThinkCapability` 到 `copyMap`

1. `ProbeThinkCapability` [thinking_probe.go L47](file://internal/app/thinking_probe.go#L47)。接收者 `*App`。签名 `func(src map[string]any, model string) (ThinkCapability, string)`。遍历 `thinkProbeForms` 时 [thinking_probe.go L78](file://internal/app/thinking_probe.go#L78)。调用见 `efforts := a.probeEffortsForForm(upURL, headers, base, form)`。局部判断 `key == ""` [thinking_probe.go L49](file://internal/app/thinking_probe.go#L49)，成立时返回 [thinking_probe.go L50](file://internal/app/thinking_probe.go#L50)。
2. `probeEffortsForForm` [thinking_probe_effort.go L110](file://internal/app/thinking_probe_effort.go#L110)。接收者 `*App`。签名 `func(upURL string, headers []HeaderKV, base map[string]any, form thinkFieldForm) []Effort`。调用见 `set, _ := a.probeEffortSet(upURL, headers, base, form)`。局部判断 `!okOn || !effortProbeAccepted(a.thinkProbeOnce(upURL, headers, onBody))` [thinking_probe_effort.go L114](file://internal/app/thinking_probe_effort.go#L114)，成立时执行 `return nil` [thinking_probe_effort.go L115](file://internal/app/thinking_probe_effort.go#L115)。
3. `probeEffortSet` [thinking_probe_effort.go L16](file://internal/app/thinking_probe_effort.go#L16)。接收者 `*App`。签名 `func(upURL string, headers []HeaderKV, base map[string]any, form thinkFieldForm) ([]Effort, string)`。调用见 `a.probeEffortValidating(upURL, headers, base, form)`。局部判断 `!effortProbeFormHasLevel(form)` [thinking_probe_effort.go L19](file://internal/app/thinking_probe_effort.go#L19)，成立时执行 `return nil, ""` [thinking_probe_effort.go L20](file://internal/app/thinking_probe_effort.go#L20)。
4. `probeEffortValidating` [thinking_probe_effort.go L45](file://internal/app/thinking_probe_effort.go#L45)。接收者 `*App`。签名 `func(upURL string, headers []HeaderKV, base map[string]any, form thinkFieldForm) bool`。调用见 `body := copyMap(base)`。局部判断 `res == nil` [thinking_probe_effort.go L53](file://internal/app/thinking_probe_effort.go#L53)，成立时执行 `return false` [thinking_probe_effort.go L54](file://internal/app/thinking_probe_effort.go#L54)。
5. `copyMap` [auth.go L279](file://internal/app/auth.go#L279)。目标定义位于本组之外。

```mermaid
flowchart TD
 F0["ProbeThinkCapability · thinking_probe.go L47"]
 F0 -->|调用 L92| F1["probeEffortsForForm · thinking_probe_effort.go L110"]
 F1 -->|调用 L117| F2["probeEffortSet · thinking_probe_effort.go L16"]
 F2 -->|调用 L22| F3["probeEffortValidating · thinking_probe_effort.go L45"]
 F3 -->|调用 L48| F4["copyMap · auth.go L279"]
```

**图表来源** [thinking_probe.go L92](file://internal/app/thinking_probe.go#L92)、[thinking_probe_effort.go L117](file://internal/app/thinking_probe_effort.go#L117)、[thinking_probe_effort.go L22](file://internal/app/thinking_probe_effort.go#L22)、[thinking_probe_effort.go L48](file://internal/app/thinking_probe_effort.go#L48)

- E1 · `thinkProbeCacheKey` 在 [thinking_cap_cache.go L14](file://internal/app/thinking_cap_cache.go#L14) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E2 · `CachedThinkCapability` 在 [thinking_cap_cache.go L41](file://internal/app/thinking_cap_cache.go#L41) 调用 `thinkProbeCacheKey`，目标定义见 [thinking_cap_cache.go L13](file://internal/app/thinking_cap_cache.go#L13)。
- E3 · `SaveThinkCapability` 在 [thinking_cap_cache.go L70](file://internal/app/thinking_cap_cache.go#L70) 调用 `Known`，目标定义见 [thinking_render.go L30](file://internal/app/thinking_render.go#L30)。
- E4 · `ResolveThinkCapability` 在 [thinking_cap_cache.go L100](file://internal/app/thinking_cap_cache.go#L100) 调用 `SourceRequestModelName`，目标定义见 [model_alias.go L120](file://internal/app/model_alias.go#L120)。
- E5 · `persistEffortJSON` 在 [thinking_cap_persist.go L24](file://internal/app/thinking_cap_persist.go#L24) 调用 `ModelMetaAll`，目标定义见 [modelmeta.go L38](file://internal/app/modelmeta.go#L38)。
- E6 · `ParseClientIntent` 在 [thinking_intent.go L56](file://internal/app/thinking_intent.go#L56) 调用 `intOf`，目标定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。
- E7 · `clientEffortLevel` 在 [thinking_intent.go L131](file://internal/app/thinking_intent.go#L131) 调用 `effortFromString`，目标定义见 [thinking_intent.go L17](file://internal/app/thinking_intent.go#L17)。
- E8 · `ProbeThinkCapability` 在 [thinking_probe.go L48](file://internal/app/thinking_probe.go#L48) 调用 `probeKey`，目标定义见 [probe.go L74](file://internal/app/probe.go#L74)。
- E9 · `probeHeaders` 在 [thinking_probe.go L121](file://internal/app/thinking_probe.go#L121) 调用 `BuildRequest`，目标定义见 [upstream.go L135](file://internal/app/upstream.go#L135)。
- E10 · `thinkProbeOnce` 在 [thinking_probe.go L137](file://internal/app/thinking_probe.go#L137) 调用 `probeHTTP`，目标定义见 [probe.go L86](file://internal/app/probe.go#L86)。
- E11 · `LoadSource` 在 [thinking_probe.go L190](file://internal/app/thinking_probe.go#L190) 调用 `QueryRow`，目标定义见 [mydb.go L124](file://internal/mydb/mydb.go#L124)。
- E12 · `probeEffortSet` 在 [thinking_probe_effort.go L19](file://internal/app/thinking_probe_effort.go#L19) 调用 `effortProbeFormHasLevel`，目标定义见 [thinking_probe_effort.go L72](file://internal/app/thinking_probe_effort.go#L72)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `SetThinkPolicy` 在 [thinkctx.go L9](file://internal/app/thinkctx.go#L9) 判断 `body == nil || policy == ""`。该分支执行 `return`，见 [thinkctx.go L10](file://internal/app/thinkctx.go#L10)。
- `SaveThinkCapability` 在 [thinking_cap_cache.go L70](file://internal/app/thinking_cap_cache.go#L70) 判断 `sourceID <= 0 || model == "" || !cap.Known()`。该分支执行 `return`，见 [thinking_cap_cache.go L71](file://internal/app/thinking_cap_cache.go#L71)。
- `persistEffortJSON` 在 [thinking_cap_persist.go L15](file://internal/app/thinking_cap_persist.go#L15) 判断 `a.DB == nil || sourceID <= 0 || strings.TrimSpace(model) == ""`。该分支执行 `return`，见 [thinking_cap_persist.go L16](file://internal/app/thinking_cap_persist.go#L16)。
- `thinkProbeOnce` 在 [thinking_probe.go L134](file://internal/app/thinking_probe.go#L134) 判断 `err != nil`。该分支执行 `return nil`，见 [thinking_probe.go L135](file://internal/app/thinking_probe.go#L135)。
- `probeEffortSet` 在 [thinking_probe_effort.go L19](file://internal/app/thinking_probe_effort.go#L19) 判断 `!effortProbeFormHasLevel(form)`。该分支执行 `return nil, ""`，见 [thinking_probe_effort.go L20](file://internal/app/thinking_probe_effort.go#L20)。
- `TicketListByUser` 在 [tickets.go L75](file://internal/app/tickets.go#L75) 判断 `a == nil || a.DB == nil || userID <= 0`。该分支执行 `return out`，见 [tickets.go L76](file://internal/app/tickets.go#L76)。
- `persistEffortJSON` 在 [thinking_cap_persist.go L20](file://internal/app/thinking_cap_persist.go#L20) 判断 `len(cap.Efforts) == 0 && cap.Form != FormNone`。该分支执行 `return`，见 [thinking_cap_persist.go L21](file://internal/app/thinking_cap_persist.go#L21)。
- `thinkProbeOnce` 在 [thinking_probe.go L138](file://internal/app/thinking_probe.go#L138) 判断 `res == nil`。该分支执行 `return nil`，见 [thinking_probe.go L139](file://internal/app/thinking_probe.go#L139)。
- `probeEffortValidating` 在 [thinking_probe_effort.go L53](file://internal/app/thinking_probe_effort.go#L53) 判断 `res == nil`。该分支执行 `return false`，见 [thinking_probe_effort.go L54](file://internal/app/thinking_probe_effort.go#L54)。
- `TicketListByUser` 在 [tickets.go L84](file://internal/app/tickets.go#L84) 判断 `err != nil`。该分支执行 `return out`，见 [tickets.go L85](file://internal/app/tickets.go#L85)。
- `persistEffortJSON` 在 [thinking_cap_persist.go L35](file://internal/app/thinking_cap_persist.go#L35) 判断 `shape.LearnedAt > 0 && sameEffortOptions(shape.Options, opts) && shape.Unsupported == unsupported && boolPtrEqual(shape.CanDisable, cap)`。该分支执行 `return`，见 [thinking_cap_persist.go L37](file://internal/app/thinking_cap_persist.go#L37)。
- `thinkProbeSawReasoning` 在 [thinking_probe.go L148](file://internal/app/thinking_probe.go#L148) 判断 `len(body) == 0`。该分支执行 `return false`，见 [thinking_probe.go L149](file://internal/app/thinking_probe.go#L149)。


**章节来源** [thinking_probe.go L47](file://internal/app/thinking_probe.go#L47)、[thinking_probe_effort.go L110](file://internal/app/thinking_probe_effort.go#L110)、[auth.go L279](file://internal/app/auth.go#L279)

## 依赖分析

实际读到 6 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `encoding/json` — [thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)
- `log` — [thinking_cap_persist.go](file://internal/app/thinking_cap_persist.go)
- `net/http` — [thinking_probe.go](file://internal/app/thinking_probe.go)
- `strings` — [thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)
- `testing` — [thinking_cap_memory_test.go](file://internal/app/thinking_cap_memory_test.go)
- `time` — [thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)

### 来自其他分组的调用

- I1 · `prepareForAttempt` 在 [attempt_build.go L102](file://internal/app/attempt_build.go#L102) 调用 `ParseClientIntent`，目标定义见 [thinking_intent.go L42](file://internal/app/thinking_intent.go#L42)。
- I2 · `prepareForAttempt` 在 [attempt_build.go L119](file://internal/app/attempt_build.go#L119) 调用 `IsZero`，目标定义见 [thinking_intent.go L12](file://internal/app/thinking_intent.go#L12)。
- I3 · `prepareForAttempt` 在 [attempt_build.go L122](file://internal/app/attempt_build.go#L122) 调用 `SetThinkPolicy`，目标定义见 [thinkctx.go L8](file://internal/app/thinkctx.go#L8)。
- I4 · `doubaoThinkOff` 在 [doubao_body_model.go L80](file://internal/app/doubao_body_model.go#L80) 调用 `effortFromString`，目标定义见 [thinking_intent.go L17](file://internal/app/thinking_intent.go#L17)。
- I5 · `TestEffortFromStringMinimalMax` 在 [effort_levels_test.go L21](file://internal/app/effort_levels_test.go#L21) 调用 `effortFromString`，目标定义见 [thinking_intent.go L17](file://internal/app/thinking_intent.go#L17)。
- I6 · `TestThinkingRenderMaxEmitsMax` 在 [effort_levels_test.go L45](file://internal/app/effort_levels_test.go#L45) 调用 `ParseClientIntent`，目标定义见 [thinking_intent.go L42](file://internal/app/thinking_intent.go#L42)。


**章节来源** [thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)、[thinking_cap_persist.go](file://internal/app/thinking_cap_persist.go)、[thinking_probe.go](file://internal/app/thinking_probe.go)

## 性能考虑

在本范围发出的调用边中，`intOf` 被指向 13 次，定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L132](file://internal/app/tiers.go#L132)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [think_form.go](file://internal/app/think_form.go)、[thinkctx.go](file://internal/app/thinkctx.go)、[thinking_cap_cache.go](file://internal/app/thinking_cap_cache.go)
