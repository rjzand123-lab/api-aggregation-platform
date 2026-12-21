# `internal/app · 26`

<cite>
**本文引用的文件**

- [models.go](file://internal/app/models.go)
- [models_decl.go](file://internal/app/models_decl.go)
- [models_decl_util.go](file://internal/app/models_decl_util.go)
- [models_list_refs.go](file://internal/app/models_list_refs.go)
- [models_list_row.go](file://internal/app/models_list_row.go)
- [moderation.go](file://internal/app/moderation.go)
- [moderation_ac.go](file://internal/app/moderation_ac.go)
- [moderation_aijudge.go](file://internal/app/moderation_aijudge.go)
- [moderation_baseline.go](file://internal/app/moderation_baseline.go)
- [moderation_circuit.go](file://internal/app/moderation_circuit.go)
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

`internal/app · 26` 覆盖 12 个文件，共 1871 行，其中按路径识别的测试文件有 2 个。文件类型分布为 go 12 个。图谱记录了 66 个符号定义和 185 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [models.go](file://internal/app/models.go)、[models_decl.go](file://internal/app/models_decl.go)、[models_decl_util.go](file://internal/app/models_decl_util.go)

## 核心组件

### 文件自述（首行摘录）

- [moderation_ac.go L1](file://internal/app/moderation_ac.go#L1) · `多模式匹配自动机（Aho-Corasick，2026-12-09）。`
- [moderation_aijudge.go L1](file://internal/app/moderation_aijudge.go#L1) · `AI 判定通道：用自有源当判定模型，问一句「这段文本可疑吗」并拿回结论（不接线）。`
- [moderation_baseline.go L1](file://internal/app/moderation_baseline.go#L1) · `「每日免费额度是否真的为本次调用买单」的判定（2026-12-09 修）。`
- [moderation_circuit.go L1](file://internal/app/moderation_circuit.go#L1) · `会话级熔断：同一会话触发过一次拦截后，后续请求不再逐条判定。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [models.go](file://internal/app/models.go) | go · 133 | `ModelsList` [models.go L39](file://internal/app/models.go#L39)、`applyEffortLevels` [models.go L72](file://internal/app/models.go#L72)、`modelRowLess` [models.go L89](file://internal/app/models.go#L89)、`boolOf2` [models.go L125](file://internal/app/models.go#L125) |
| [models_decl.go](file://internal/app/models_decl.go) | go · 188 | `Any` [models_decl.go L61](file://internal/app/models_decl.go#L61)、`ParseModelDecl` [models_decl.go L71](file://internal/app/models_decl.go#L71) |
| [models_decl_util.go](file://internal/app/models_decl_util.go) | go · 81 | `boolPtr` [models_decl_util.go L11](file://internal/app/models_decl_util.go#L11)、`boolOfAny` [models_decl_util.go L16](file://internal/app/models_decl_util.go#L16)、`strListOf` [models_decl_util.go L32](file://internal/app/models_decl_util.go#L32)、`ThinkCapabilityFromDecl` [models_decl_util.go L60](file://internal/app/models_decl_util.go#L60) |
| [models_list_refs.go](file://internal/app/models_list_refs.go) | go · 77 | `modelsCollectRefs` [models_list_refs.go L15](file://internal/app/models_list_refs.go#L15)、`aggregateSourceCaps` [models_list_refs.go L57](file://internal/app/models_list_refs.go#L57) |
| [models_list_row.go](file://internal/app/models_list_row.go) | go · 127 | `modelVisionAny` [models_list_row.go L14](file://internal/app/models_list_row.go#L14)、`modelBuildCapability` [models_list_row.go L41](file://internal/app/models_list_row.go#L41)、`modelBuildLabels` [models_list_row.go L60](file://internal/app/models_list_row.go#L60)、`modelBuildRow` [models_list_row.go L94](file://internal/app/models_list_row.go#L94) |
| [moderation.go](file://internal/app/moderation.go) | go · 235 | `DetectorList` [moderation.go L102](file://internal/app/moderation.go#L102)、`PackEnabledFor` [moderation.go L113](file://internal/app/moderation.go#L113)、`ModerationConfigOf` [moderation.go L129](file://internal/app/moderation.go#L129)、`parseIntSet` [moderation.go L150](file://internal/app/moderation.go#L150) |
| [moderation_ac.go](file://internal/app/moderation_ac.go) | go · 219 | `buildMatcher` [moderation_ac.go L44](file://internal/app/moderation_ac.go#L44)、`buildFail` [moderation_ac.go L76](file://internal/app/moderation_ac.go#L76)、`scanPatterns` [moderation_ac.go L111](file://internal/app/moderation_ac.go#L111)、`scanLeetPatterns` [moderation_ac.go L133](file://internal/app/moderation_ac.go#L133) |
| [moderation_aijudge.go](file://internal/app/moderation_aijudge.go) | go · 359 | `ModerationAIJudgeTimeout` [moderation_aijudge.go L16](file://internal/app/moderation_aijudge.go#L16)、`ModerationAITruncateForJudge` [moderation_aijudge.go L32](file://internal/app/moderation_aijudge.go#L32)、`moderationAIJudgeTierGroups` [moderation_aijudge.go L42](file://internal/app/moderation_aijudge.go#L42)、`moderationAIJudgePrompt` [moderation_aijudge.go L92](file://internal/app/moderation_aijudge.go#L92) |
| [moderation_aijudge_test.go](file://internal/app/moderation_aijudge_test.go)（测试） | go · 240 | `mkJudgeSrc` [moderation_aijudge_test.go L11](file://internal/app/moderation_aijudge_test.go#L11)、`TestAIJudgeParseVerdict` [moderation_aijudge_test.go L21](file://internal/app/moderation_aijudge_test.go#L21)、`TestAIJudgeTierOrder` [moderation_aijudge_test.go L55](file://internal/app/moderation_aijudge_test.go#L55)、`TestAIJudgeTierRange` [moderation_aijudge_test.go L76](file://internal/app/moderation_aijudge_test.go#L76) |
| [moderation_baseline.go](file://internal/app/moderation_baseline.go) | go · 48 | `FreeDailyPaysFor` [moderation_baseline.go L28](file://internal/app/moderation_baseline.go#L28) |
| [moderation_baseline_test.go](file://internal/app/moderation_baseline_test.go)（测试） | go · 82 | `paidPack` [moderation_baseline_test.go L15](file://internal/app/moderation_baseline_test.go#L15)、`TestFreeDailyPaysForPaidPackFirst` [moderation_baseline_test.go L30](file://internal/app/moderation_baseline_test.go#L30)、`TestFreeDailyPaysForOnlyDaily` [moderation_baseline_test.go L47](file://internal/app/moderation_baseline_test.go#L47)、`TestFreeDailyPaysForExhausted` [moderation_baseline_test.go L60](file://internal/app/moderation_baseline_test.go#L60) |
| [moderation_circuit.go](file://internal/app/moderation_circuit.go) | go · 82 | `moderationCircuitKey` [moderation_circuit.go L25](file://internal/app/moderation_circuit.go#L25)、`ModerationCircuitOpen` [moderation_circuit.go L38](file://internal/app/moderation_circuit.go#L38)、`ModerationCircuitTrip` [moderation_circuit.go L54](file://internal/app/moderation_circuit.go#L54)、`ModerationCircuitReset` [moderation_circuit.go L72](file://internal/app/moderation_circuit.go#L72) |


**章节来源** [moderation_ac.go L1](file://internal/app/moderation_ac.go#L1)、[moderation_aijudge.go L1](file://internal/app/moderation_aijudge.go#L1)、[moderation_baseline.go L1](file://internal/app/moderation_baseline.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["ModelsList · models.go L39"]
 N2["modelsCollectRefs · models_list_refs.go L15"]
 N1 -->|L43| N2
 N3["applyEffortLevels · models.go L72"]
 N4["EffortUnion · effort.go L50"]
 N3 -->|L73| N4
 N5["ParseModelDecl · models_decl.go L71"]
 N6["strListOf · models_decl_util.go L32"]
 N5 -->|L78| N6
 N7["ThinkCapabilityFromDecl · models_decl_util.go L60"]
 N8["Known · thinking_render.go L30"]
 N7 -->|L75| N8
 N9["SourcesForUser · sources.go L53"]
 N2 -->|L25| N9
 N10["aggregateSourceCaps · models_list_refs.go L57"]
 N11["SourceCaps · modelcaps.go L70"]
 N10 -->|L58| N11
 N12["modelBuildRow · models_list_row.go L94"]
 N13["modelVisionAny · models_list_row.go L14"]
 N12 -->|L112| N13
 N14["DetectorList · moderation.go L102"]
 N15["Enabled · detector.go L54"]
 N14 -->|L105| N15
```

**图表来源** [models.go L43](file://internal/app/models.go#L43)、[models.go L73](file://internal/app/models.go#L73)、[models_decl.go L78](file://internal/app/models_decl.go#L78)、[models_decl_util.go L75](file://internal/app/models_decl_util.go#L75)、[models_list_refs.go L25](file://internal/app/models_list_refs.go#L25)、[models_list_refs.go L58](file://internal/app/models_list_refs.go#L58)、[models_list_row.go L112](file://internal/app/models_list_row.go#L112)、[moderation.go L105](file://internal/app/moderation.go#L105)


**章节来源** [models.go L43](file://internal/app/models.go#L43)、[models_decl.go L78](file://internal/app/models_decl.go#L78)、[models_decl_util.go L75](file://internal/app/models_decl_util.go#L75)

## 详细分析

从本组文件可追踪到 24 个其他分组，另有 59 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `ModelsList` 到 `SourceCaps`

1. `ModelsList` [models.go L39](file://internal/app/models.go#L39)。接收者 `*App`。签名 `func(keyType *int, userID *int, tierMask *int, prefer string) []ModelRow`。调用见 `refs, byPubID, capsByPubID, hasCapsEntry := a.modelsCollectRefs(keyType, userID, tierMask)`。末尾为 `return rows` [models.go L66](file://internal/app/models.go#L66)。
2. `modelsCollectRefs` [models_list_refs.go L15](file://internal/app/models_list_refs.go#L15)。接收者 `*App`。遍历 `a.SourcesForUser(userID)` 时 [models_list_refs.go L25](file://internal/app/models_list_refs.go#L25)。调用见 `a.aggregateSourceCaps(sid, tier, capsByPubID, hasCapsEntry)`。末尾为 `return refs, byPubID, capsByPubID, hasCapsEntry` [models_list_refs.go L49](file://internal/app/models_list_refs.go#L49)。
3. `aggregateSourceCaps` [models_list_refs.go L57](file://internal/app/models_list_refs.go#L57)。接收者 `*App`。签名 `func(sid, tier int, capsByPubID map[string]map[string]bool, hasCapsEntry map[string]bool)`。调用见 `a.SourceCaps(sid)`。
4. `SourceCaps` [modelcaps.go L70](file://internal/app/modelcaps.go#L70)。目标定义位于本组之外。

```mermaid
flowchart TD
 F0["ModelsList · models.go L39"]
 F0 -->|调用 L43| F1["modelsCollectRefs · models_list_refs.go L15"]
 F1 -->|调用 L31| F2["aggregateSourceCaps · models_list_refs.go L57"]
 F2 -->|调用 L58| F3["SourceCaps · modelcaps.go L70"]
```

**图表来源** [models.go L43](file://internal/app/models.go#L43)、[models_list_refs.go L31](file://internal/app/models_list_refs.go#L31)、[models_list_refs.go L58](file://internal/app/models_list_refs.go#L58)

- E1 · `ModelsList` 在 [models.go L43](file://internal/app/models.go#L43) 调用 `modelsCollectRefs`，目标定义见 [models_list_refs.go L15](file://internal/app/models_list_refs.go#L15)。
- E2 · `applyEffortLevels` 在 [models.go L73](file://internal/app/models.go#L73) 调用 `EffortUnion`，目标定义见 [effort.go L50](file://internal/app/effort.go#L50)。
- E3 · `ParseModelDecl` 在 [models_decl.go L78](file://internal/app/models_decl.go#L78) 调用 `strListOf`，目标定义见 [models_decl_util.go L32](file://internal/app/models_decl_util.go#L32)。
- E4 · `ThinkCapabilityFromDecl` 在 [models_decl_util.go L75](file://internal/app/models_decl_util.go#L75) 调用 `Known`，目标定义见 [thinking_render.go L30](file://internal/app/thinking_render.go#L30)。
- E5 · `modelsCollectRefs` 在 [models_list_refs.go L25](file://internal/app/models_list_refs.go#L25) 调用 `SourcesForUser`，目标定义见 [sources.go L53](file://internal/app/sources.go#L53)。
- E6 · `aggregateSourceCaps` 在 [models_list_refs.go L58](file://internal/app/models_list_refs.go#L58) 调用 `SourceCaps`，目标定义见 [modelcaps.go L70](file://internal/app/modelcaps.go#L70)。
- E7 · `modelBuildRow` 在 [models_list_row.go L112](file://internal/app/models_list_row.go#L112) 调用 `modelVisionAny`，目标定义见 [models_list_row.go L14](file://internal/app/models_list_row.go#L14)。
- E8 · `DetectorList` 在 [moderation.go L105](file://internal/app/moderation.go#L105) 调用 `Enabled`，目标定义见 [detector.go L54](file://internal/risk/detector.go#L54)。
- E9 · `PackEnabledFor` 在 [moderation.go L117](file://internal/app/moderation.go#L117) 调用 `isModerationBaselineSource`，目标定义见 [moderation.go L229](file://internal/app/moderation.go#L229)。
- E10 · `ModerationConfigOf` 在 [moderation.go L131](file://internal/app/moderation.go#L131) 调用 `SettingInt`，目标定义见 [settings.go L60](file://internal/app/settings.go#L60)。
- E11 · `parseIntSet` 在 [moderation.go L152](file://internal/app/moderation.go#L152) 调用 `splitAny`，目标定义见 [billing.go L136](file://internal/app/billing.go#L136)。
- E12 · `ModerationInScope` 在 [moderation.go L187](file://internal/app/moderation.go#L187) 调用 `moderationKeyHit`，目标定义见 [moderation.go L213](file://internal/app/moderation.go#L213)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `modelRowLess` 在 [models.go L99](file://internal/app/models.go#L99) 判断 `ai != aj`。该分支执行 `return aj < ai`，见 [models.go L100](file://internal/app/models.go#L100)。
- `ParseModelDecl` 在 [models_decl.go L73](file://internal/app/models_decl.go#L73) 判断 `raw == nil`。该分支执行 `return out`，见 [models_decl.go L74](file://internal/app/models_decl.go#L74)。
- `modelBuildLabels` 在 [models_list_row.go L67](file://internal/app/models_list_row.go#L67) 判断 `m == nil`。该分支执行 `return labels`，见 [models_list_row.go L68](file://internal/app/models_list_row.go#L68)。
- `PackEnabledFor` 在 [moderation.go L114](file://internal/app/moderation.go#L114) 判断 `!c.Detectors[risk.DetectorPack]`。该分支执行 `return false`，见 [moderation.go L115](file://internal/app/moderation.go#L115)。
- `scanRulesIn` 在 [moderation_ac.go L195](file://internal/app/moderation_ac.go#L195) 判断 `strings.TrimSpace(text) == ""`。该分支执行 `return out`，见 [moderation_ac.go L196](file://internal/app/moderation_ac.go#L196)。
- `moderationAIJudgeSources` 在 [moderation_aijudge.go L240](file://internal/app/moderation_aijudge.go#L240) 判断 `hi < lo`。该分支执行 `return nil`，见 [moderation_aijudge.go L241](file://internal/app/moderation_aijudge.go#L241)。
- `FreeDailyPaysFor` 在 [moderation_baseline.go L29](file://internal/app/moderation_baseline.go#L29) 判断 `a == nil || c == nil || c.UserID == nil || *c.UserID <= 0`。该分支执行 `return false`，见 [moderation_baseline.go L30](file://internal/app/moderation_baseline.go#L30)。
- `moderationCircuitKey` 在 [moderation_circuit.go L27](file://internal/app/moderation_circuit.go#L27) 判断 `key == "" || len(key) > moderationCircuitMaxKeyLen`。该分支执行 `return ""`，见 [moderation_circuit.go L29](file://internal/app/moderation_circuit.go#L29)。
- `modelRowLess` 在 [models.go L104](file://internal/app/models.go#L104) 判断 `fi != fj`。该分支执行 `return fj`，见 [models.go L105](file://internal/app/models.go#L105)。
- `PackEnabledFor` 在 [moderation.go L117](file://internal/app/moderation.go#L117) 判断 `c.PackBaseline && (onFreeDaily || isModerationBaselineSource(sourceName))`。该分支执行 `return true`，见 [moderation.go L118](file://internal/app/moderation.go#L118)。
- `scanRulesIn` 在 [moderation_ac.go L206](file://internal/app/moderation_ac.go#L206) 判断 `len(hits) == 0`。该分支执行 `return out`，见 [moderation_ac.go L207](file://internal/app/moderation_ac.go#L207)。
- `moderationAIJudgePickKey` 在 [moderation_aijudge.go L278](file://internal/app/moderation_aijudge.go#L278) 判断 `len(keys) == 0`。该分支执行 `return "", nil`，见 [moderation_aijudge.go L279](file://internal/app/moderation_aijudge.go#L279)。


**章节来源** [models.go L39](file://internal/app/models.go#L39)、[models_list_refs.go L15](file://internal/app/models_list_refs.go#L15)、[modelcaps.go L70](file://internal/app/modelcaps.go#L70)

## 依赖分析

实际读到 11 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `aiapigo/internal/app/usergrant` — [moderation_baseline_test.go](file://internal/app/moderation_baseline_test.go)
- `aiapigo/internal/redisclient` — [moderation_circuit.go](file://internal/app/moderation_circuit.go)
- `aiapigo/internal/risk` — [moderation.go](file://internal/app/moderation.go)
- `context` — [moderation_aijudge.go](file://internal/app/moderation_aijudge.go)
- `encoding/json` — [moderation_aijudge.go](file://internal/app/moderation_aijudge.go)
- `errors` — [moderation_circuit.go](file://internal/app/moderation_circuit.go)
- `sort` — [models.go](file://internal/app/models.go)
- `strings` — [models_decl.go](file://internal/app/models_decl.go)
- `sync` — [moderation_ac.go](file://internal/app/moderation_ac.go)
- `testing` — [moderation_aijudge_test.go](file://internal/app/moderation_aijudge_test.go)
- `time` — [models.go](file://internal/app/models.go)

### 来自其他分组的调用

- I1 · `TestModerationCircuitEmptyKeyIsInert` 在 [moderation_circuit_test.go L52](file://internal/app/moderation_circuit_test.go#L52) 调用 `ModerationCircuitOpen`，目标定义见 [moderation_circuit.go L38](file://internal/app/moderation_circuit.go#L38)。
- I2 · `TestModerationCircuitEmptyKeyIsInert` 在 [moderation_circuit_test.go L55](file://internal/app/moderation_circuit_test.go#L55) 调用 `ModerationCircuitTrip`，目标定义见 [moderation_circuit.go L54](file://internal/app/moderation_circuit.go#L54)。
- I3 · `TestModerationCircuitEmptyKeyIsInert` 在 [moderation_circuit_test.go L56](file://internal/app/moderation_circuit_test.go#L56) 调用 `ModerationCircuitOpen`，目标定义见 [moderation_circuit.go L38](file://internal/app/moderation_circuit.go#L38)。
- I4 · `TestModerationCircuitEmptyKeyIsInert` 在 [moderation_circuit_test.go L59](file://internal/app/moderation_circuit_test.go#L59) 调用 `ModerationCircuitReset`，目标定义见 [moderation_circuit.go L72](file://internal/app/moderation_circuit.go#L72)。
- I5 · `TestModerationCircuitTripThenReset` 在 [moderation_circuit_test.go L73](file://internal/app/moderation_circuit_test.go#L73) 调用 `ModerationCircuitReset`，目标定义见 [moderation_circuit.go L72](file://internal/app/moderation_circuit.go#L72)。
- I6 · `TestModerationCircuitTripThenReset` 在 [moderation_circuit_test.go L75](file://internal/app/moderation_circuit_test.go#L75) 调用 `ModerationCircuitOpen`，目标定义见 [moderation_circuit.go L38](file://internal/app/moderation_circuit.go#L38)。


**章节来源** [moderation_baseline_test.go](file://internal/app/moderation_baseline_test.go)、[moderation_circuit.go](file://internal/app/moderation_circuit.go)、[moderation.go](file://internal/app/moderation.go)

## 性能考虑

在本范围发出的调用边中，`boolPtr` 被指向 16 次，定义见 [models_decl_util.go L11](file://internal/app/models_decl_util.go#L11)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [models_decl_util.go L11](file://internal/app/models_decl_util.go#L11)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [models.go](file://internal/app/models.go)、[models_decl.go](file://internal/app/models_decl.go)、[models_decl_util.go](file://internal/app/models_decl_util.go)
