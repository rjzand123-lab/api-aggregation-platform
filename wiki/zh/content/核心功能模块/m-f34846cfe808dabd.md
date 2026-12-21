# `internal/app · 25`

<cite>
**本文引用的文件**

- [model_identity.go](file://internal/app/model_identity.go)
- [model_identity_resolve.go](file://internal/app/model_identity_resolve.go)
- [model_len_scan.go](file://internal/app/model_len_scan.go)
- [modelcap_for.go](file://internal/app/modelcap_for.go)
- [modelcaps.go](file://internal/app/modelcaps.go)
- [modelmeta.go](file://internal/app/modelmeta.go)
- [modelmeta_cache.go](file://internal/app/modelmeta_cache.go)
- [modelmeta_retry.go](file://internal/app/modelmeta_retry.go)
- [modelmeta_write.go](file://internal/app/modelmeta_write.go)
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

`internal/app · 25` 覆盖 12 个文件，共 1638 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 12 个。图谱记录了 57 个符号定义和 157 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [model_identity.go](file://internal/app/model_identity.go)、[model_identity_resolve.go](file://internal/app/model_identity_resolve.go)、[model_identity_resolve_test.go](file://internal/app/model_identity_resolve_test.go)

## 核心组件

### 文件自述（首行摘录）

- [model_identity.go L1](file://internal/app/model_identity.go#L1) · `模块 B：模型身份保障（记录真实上游模型 + 换源漂移检测）`
- [model_identity_resolve.go L1](file://internal/app/model_identity_resolve.go#L1) · `统一模型身份解析（2026-11-30 架构改造 · 阶段 2 基础）`
- [modelcap_for.go L1](file://internal/app/modelcap_for.go#L1) · `模型能力的「别名感知」读取`
- [modelmeta_cache.go L1](file://internal/app/modelmeta_cache.go#L1) · `model_meta 全量缓存（2026-12-06）。`
- [modelmeta_retry.go L1](file://internal/app/modelmeta_retry.go#L1) · `model_meta 缓存失效失败的补偿重试（2026-12-06）。`
- [modelmeta_write.go L1](file://internal/app/modelmeta_write.go#L1) · `model_meta 的写入路径（2026-11-24 新增）`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [model_identity.go](file://internal/app/model_identity.go) | go · 106 | `ModelIdentityRemember` [model_identity.go L33](file://internal/app/model_identity.go#L33)、`ModelIdentityDriftCheck` [model_identity.go L69](file://internal/app/model_identity.go#L69)、`UpstreamModelName` [model_identity.go L91](file://internal/app/model_identity.go#L91)、`ModelIdentityRecordChange` [model_identity.go L101](file://internal/app/model_identity.go#L101) |
| [model_identity_resolve.go](file://internal/app/model_identity_resolve.go) | go · 137 | `ResolveModelIdentity` [model_identity_resolve.go L60](file://internal/app/model_identity_resolve.go#L60)、`mapModelFromSourceModel` [model_identity_resolve.go L85](file://internal/app/model_identity_resolve.go#L85)、`capabilityModelOverride` [model_identity_resolve.go L110](file://internal/app/model_identity_resolve.go#L110)、`UpstreamModelNameOf` [model_identity_resolve.go L132](file://internal/app/model_identity_resolve.go#L132) |
| [model_identity_resolve_test.go](file://internal/app/model_identity_resolve_test.go)（测试） | go · 126 | `TestResolveModelIdentitySeparatesCapability` [model_identity_resolve_test.go L13](file://internal/app/model_identity_resolve_test.go#L13)、`TestResolveModelIdentityExplicitCapabilityOverride` [model_identity_resolve_test.go L32](file://internal/app/model_identity_resolve_test.go#L32)、`TestResolveModelIdentityNoAliasUnchanged` [model_identity_resolve_test.go L48](file://internal/app/model_identity_resolve_test.go#L48)、`TestBuildAttemptRequestFromRawIgnoresPrevious` [model_identity_resolve_test.go L65](file://internal/app/model_identity_resolve_test.go#L65) |
| [model_len_scan.go](file://internal/app/model_len_scan.go) | go · 192 | `ScanContextWindow` [model_len_scan.go L71](file://internal/app/model_len_scan.go#L71)、`ScanMaxOutput` [model_len_scan.go L76](file://internal/app/model_len_scan.go#L76)、`scanByPatterns` [model_len_scan.go L84](file://internal/app/model_len_scan.go#L84)、`scanByPatternsDepth` [model_len_scan.go L98](file://internal/app/model_len_scan.go#L98) |
| [modelcap_for.go](file://internal/app/modelcap_for.go) | go · 43 | `ModelCapIntFor` [modelcap_for.go L41](file://internal/app/modelcap_for.go#L41) |
| [modelcap_for_test.go](file://internal/app/modelcap_for_test.go)（测试） | go · 68 | `aliasTestSrc` [modelcap_for_test.go L13](file://internal/app/modelcap_for_test.go#L13)、`TestModelCapIntForResolvesAlias` [modelcap_for_test.go L23](file://internal/app/modelcap_for_test.go#L23)、`TestModelCapIntForRealNameUnchanged` [modelcap_for_test.go L31](file://internal/app/modelcap_for_test.go#L31)、`TestModelCapIntForNoAliasUnchanged` [modelcap_for_test.go L41](file://internal/app/modelcap_for_test.go#L41) |
| [modelcaps.go](file://internal/app/modelcaps.go) | go · 130 | `capsFromCache` [modelcaps.go L36](file://internal/app/modelcaps.go#L36)、`SourceCaps` [modelcaps.go L70](file://internal/app/modelcaps.go#L70)、`capsWriteCache` [modelcaps.go L97](file://internal/app/modelcaps.go#L97)、`probeAndCacheCaps` [modelcaps.go L119](file://internal/app/modelcaps.go#L119) |
| [modelmeta.go](file://internal/app/modelmeta.go) | go · 230 | `ModelMetaAll` [modelmeta.go L38](file://internal/app/modelmeta.go#L38)、`loadModelMetaAll` [modelmeta.go L50](file://internal/app/modelmeta.go#L50)、`ModelCatalogLabels` [modelmeta.go L140](file://internal/app/modelmeta.go#L140)、`ModelCatalogAll` [modelmeta.go L189](file://internal/app/modelmeta.go#L189) |
| [modelmeta_cache.go](file://internal/app/modelmeta_cache.go) | go · 178 | `modelMetaCached` [modelmeta_cache.go L68](file://internal/app/modelmeta_cache.go#L68)、`modelMetaCacheL1` [modelmeta_cache.go L100](file://internal/app/modelmeta_cache.go#L100)、`modelMetaCacheStore` [modelmeta_cache.go L108](file://internal/app/modelmeta_cache.go#L108)、`ModelMetaInvalidate` [modelmeta_cache.go L127](file://internal/app/modelmeta_cache.go#L127) |
| [modelmeta_retry.go](file://internal/app/modelmeta_retry.go) | go · 105 | `modelMetaInvalidatePending` [modelmeta_retry.go L46](file://internal/app/modelmeta_retry.go#L46)、`ModelMetaRetryInvalidations` [modelmeta_retry.go L65](file://internal/app/modelmeta_retry.go#L65)、`ModelMetaInvalidatePendingCount` [modelmeta_retry.go L101](file://internal/app/modelmeta_retry.go#L101) |
| [modelmeta_write.go](file://internal/app/modelmeta_write.go) | go · 285 | `ModelMetaSave` [modelmeta_write.go L35](file://internal/app/modelmeta_write.go#L35)、`clamped` [modelmeta_write.go L103](file://internal/app/modelmeta_write.go#L103)、`clampTokenPtr` [modelmeta_write.go L123](file://internal/app/modelmeta_write.go#L123)、`ModelMetaSaveMap` [modelmeta_write.go L142](file://internal/app/modelmeta_write.go#L142) |
| [modelmeta_write_test.go](file://internal/app/modelmeta_write_test.go)（测试） | go · 38 | `TestStrPtrOfEffortJSONObject` [modelmeta_write_test.go L9](file://internal/app/modelmeta_write_test.go#L9)、`TestStrPtrOfStringAndMissing` [modelmeta_write_test.go L26](file://internal/app/modelmeta_write_test.go#L26) |


**章节来源** [model_identity.go L1](file://internal/app/model_identity.go#L1)、[model_identity_resolve.go L1](file://internal/app/model_identity_resolve.go#L1)、[modelcap_for.go L1](file://internal/app/modelcap_for.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["ModelIdentityRemember · model_identity.go L33"]
 N2["Itoa · numberutil.go L88"]
 N1 -->|L38| N2
 N3["ModelIdentityDriftCheck · model_identity.go L69"]
 N3 -->|L79| N1
 N4["UpstreamModelName · model_identity.go L91"]
 N5["SourceMapModel · sources.go L279"]
 N4 -->|L95| N5
 N6["ModelIdentityRecordChange · model_identity.go L101"]
 N7["Set · quality.go L120"]
 N6 -->|L102| N7
 N8["ResolveModelIdentity · model_identity_resolve.go L60"]
 N9["intOf · tiers.go L132"]
 N8 -->|L63| N9
 N10["mapModelFromSourceModel · model_identity_resolve.go L85"]
 N11["jsonMap · app.go L191"]
 N10 -->|L89| N11
 N12["capabilityModelOverride · model_identity_resolve.go L110"]
 N13["strOf · tiers.go L153"]
 N12 -->|L111| N13
 N14["ScanContextWindow · model_len_scan.go L71"]
 N15["scanByPatterns · model_len_scan.go L84"]
 N14 -->|L72| N15
```

**图表来源** [model_identity.go L38](file://internal/app/model_identity.go#L38)、[model_identity.go L79](file://internal/app/model_identity.go#L79)、[model_identity.go L95](file://internal/app/model_identity.go#L95)、[model_identity.go L102](file://internal/app/model_identity.go#L102)、[model_identity_resolve.go L63](file://internal/app/model_identity_resolve.go#L63)、[model_identity_resolve.go L89](file://internal/app/model_identity_resolve.go#L89)、[model_identity_resolve.go L111](file://internal/app/model_identity_resolve.go#L111)、[model_len_scan.go L72](file://internal/app/model_len_scan.go#L72)


**章节来源** [model_identity.go L38](file://internal/app/model_identity.go#L38)、[model_identity_resolve.go L63](file://internal/app/model_identity_resolve.go#L63)、[model_len_scan.go L72](file://internal/app/model_len_scan.go#L72)

## 详细分析

从本组文件可追踪到 14 个其他分组，另有 70 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `SourceCaps` 到 `SetEX`

1. `SourceCaps` [modelcaps.go L70](file://internal/app/modelcaps.go#L70)。接收者 `*App`。签名 `func(sourceID int) map[string]ModelCaps`。调用见 `m = a.probeAndCacheCaps(sourceID)`。末尾为 `return m` [modelcaps.go L90](file://internal/app/modelcaps.go#L90)。
2. `probeAndCacheCaps` [modelcaps.go L119](file://internal/app/modelcaps.go#L119)。接收者 `*App`。签名 `func(sourceID int) map[string]ModelCaps`。调用见 `a.capsWriteCache(sourceID, res.Caps)`。局部判断 `src == nil` [modelcaps.go L121](file://internal/app/modelcaps.go#L121)，成立时执行 `return nil` [modelcaps.go L122](file://internal/app/modelcaps.go#L122)。
3. `capsWriteCache` [modelcaps.go L97](file://internal/app/modelcaps.go#L97)。接收者 `*App`。签名 `func(sourceID int, caps map[string]ModelCaps)`。调用位于 `err == nil` 成立的分支 [modelcaps.go L99](file://internal/app/modelcaps.go#L99)。调用见 `serr := a.Redis.SetEX(key, capsCacheTTL, string(raw))`。
4. `SetEX` [redis.go L230](file://internal/redisclient/redis.go#L230)。目标定义位于本组之外。
- **变更影响** 若调整 `SetEX`，还需检查 `ModelIdentityRemember` 在 [model_identity.go L56](file://internal/app/model_identity.go#L56) 的调用。

```mermaid
flowchart TD
 F0["SourceCaps · modelcaps.go L70"]
 F0 -->|调用 L86| F1["probeAndCacheCaps · modelcaps.go L119"]
 F1 -->|调用 L128| F2["capsWriteCache · modelcaps.go L97"]
 F2 -->|调用 L105| F3["SetEX · redis.go L230"]
```

**图表来源** [modelcaps.go L86](file://internal/app/modelcaps.go#L86)、[modelcaps.go L128](file://internal/app/modelcaps.go#L128)、[modelcaps.go L105](file://internal/app/modelcaps.go#L105)

- E1 · `ModelIdentityRemember` 在 [model_identity.go L38](file://internal/app/model_identity.go#L38) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E2 · `ModelIdentityDriftCheck` 在 [model_identity.go L79](file://internal/app/model_identity.go#L79) 调用 `ModelIdentityRemember`，目标定义见 [model_identity.go L33](file://internal/app/model_identity.go#L33)。
- E3 · `UpstreamModelName` 在 [model_identity.go L95](file://internal/app/model_identity.go#L95) 调用 `SourceMapModel`，目标定义见 [sources.go L279](file://internal/app/sources.go#L279)。
- E4 · `ModelIdentityRecordChange` 在 [model_identity.go L102](file://internal/app/model_identity.go#L102) 调用 `Set`，目标定义见 [quality.go L120](file://internal/app/quality.go#L120)。
- E5 · `ResolveModelIdentity` 在 [model_identity_resolve.go L63](file://internal/app/model_identity_resolve.go#L63) 调用 `intOf`，目标定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。
- E6 · `mapModelFromSourceModel` 在 [model_identity_resolve.go L89](file://internal/app/model_identity_resolve.go#L89) 调用 `jsonMap`，目标定义见 [app.go L191](file://internal/app/app.go#L191)。
- E7 · `capabilityModelOverride` 在 [model_identity_resolve.go L111](file://internal/app/model_identity_resolve.go#L111) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E8 · `ScanContextWindow` 在 [model_len_scan.go L72](file://internal/app/model_len_scan.go#L72) 调用 `scanByPatterns`，目标定义见 [model_len_scan.go L84](file://internal/app/model_len_scan.go#L84)。
- E9 · `scanByPatterns` 在 [model_len_scan.go L85](file://internal/app/model_len_scan.go#L85) 调用 `scanByPatternsDepth`，目标定义见 [model_len_scan.go L98](file://internal/app/model_len_scan.go#L98)。
- E10 · `scanByPatternsDepth` 在 [model_len_scan.go L110](file://internal/app/model_len_scan.go#L110) 调用 `normalizeKey`，目标定义见 [model_len_scan.go L182](file://internal/app/model_len_scan.go#L182)。
- E11 · `ctxValueOf` 在 [model_len_scan.go L158](file://internal/app/model_len_scan.go#L158) 调用 `atoiSafe`，目标定义见 [tiers.go L105](file://internal/app/tiers.go#L105)。
- E12 · `ModelCapIntFor` 在 [modelcap_for.go L42](file://internal/app/modelcap_for.go#L42) 调用 `ModelCapInt`，目标定义见 [contextmode.go L10](file://internal/app/contextmode.go#L10)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `ModelIdentityRemember` 在 [model_identity.go L34](file://internal/app/model_identity.go#L34) 判断 `a.Redis == nil`。该分支执行 `return 0, false`，见 [model_identity.go L35](file://internal/app/model_identity.go#L35)。
- `mapModelFromSourceModel` 在 [model_identity_resolve.go L86](file://internal/app/model_identity_resolve.go#L86) 判断 `sourceModel == ""`。该分支执行 `return sourceModel`，见 [model_identity_resolve.go L87](file://internal/app/model_identity_resolve.go#L87)。
- `scanByPatternsDepth` 在 [model_len_scan.go L99](file://internal/app/model_len_scan.go#L99) 判断 `obj == nil`。该分支执行 `return 0`，见 [model_len_scan.go L100](file://internal/app/model_len_scan.go#L100)。
- `capsFromCache` 在 [modelcaps.go L40](file://internal/app/modelcaps.go#L40) 判断 `json.Unmarshal([]byte(raw), &m) == nil`。该分支执行 `return m`，见 [modelcaps.go L41](file://internal/app/modelcaps.go#L41)。
- `loadModelMetaAll` 在 [modelmeta.go L56](file://internal/app/modelmeta.go#L56) 判断 `err != nil`。该分支执行 `return out`，见 [modelmeta.go L58](file://internal/app/modelmeta.go#L58)。
- `modelMetaCached` 在 [modelmeta_cache.go L90](file://internal/app/modelmeta_cache.go#L90) 判断 `len(out) == 0`。该分支执行 `return out`，见 [modelmeta_cache.go L92](file://internal/app/modelmeta_cache.go#L92)。
- `modelMetaInvalidatePending` 在 [modelmeta_retry.go L47](file://internal/app/modelmeta_retry.go#L47) 判断 `cacheKey == ""`。该分支执行 `return`，见 [modelmeta_retry.go L48](file://internal/app/modelmeta_retry.go#L48)。
- `ModelMetaSave` 在 [modelmeta_write.go L36](file://internal/app/modelmeta_write.go#L36) 判断 `sourceID <= 0 || modelID == ""`。该分支执行 `return nil`，见 [modelmeta_write.go L37](file://internal/app/modelmeta_write.go#L37)。
- `ModelIdentityRemember` 在 [model_identity.go L41](file://internal/app/model_identity.go#L41) 判断 `err != nil`。该分支执行 `return 0, false`，见 [model_identity.go L42](file://internal/app/model_identity.go#L42)。
- `mapModelFromSourceModel` 在 [model_identity_resolve.go L97](file://internal/app/model_identity_resolve.go#L97) 判断 `strings.ToLower(strings.TrimSpace(k)) == low`。该分支执行 `return v`，见 [model_identity_resolve.go L98](file://internal/app/model_identity_resolve.go#L98)。
- `ctxValueOf` 在 [model_len_scan.go L145](file://internal/app/model_len_scan.go#L145) 判断 `n >= lo && n <= hi`。该分支执行 `return n`，见 [model_len_scan.go L146](file://internal/app/model_len_scan.go#L146)。
- `capsFromCache` 在 [modelcaps.go L46](file://internal/app/modelcaps.go#L46) 判断 `err != nil`。该分支执行 `return nil`，见 [modelcaps.go L47](file://internal/app/modelcaps.go#L47)。


**章节来源** [modelcaps.go L70](file://internal/app/modelcaps.go#L70)、[redis.go L230](file://internal/redisclient/redis.go#L230)、[model_identity.go L56](file://internal/app/model_identity.go#L56)

## 依赖分析

实际读到 11 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `crypto/sha256` — [model_identity.go](file://internal/app/model_identity.go)
- `encoding/hex` — [model_identity.go](file://internal/app/model_identity.go)
- `encoding/json` — [modelcaps.go](file://internal/app/modelcaps.go)
- `log` — [modelmeta_cache.go](file://internal/app/modelmeta_cache.go)
- `os` — [modelcaps.go](file://internal/app/modelcaps.go)
- `path/filepath` — [modelcaps.go](file://internal/app/modelcaps.go)
- `sort` — [model_len_scan.go](file://internal/app/model_len_scan.go)
- `strings` — [model_identity.go](file://internal/app/model_identity.go)
- `sync` — [modelmeta_retry.go](file://internal/app/modelmeta_retry.go)
- `testing` — [model_identity_resolve_test.go](file://internal/app/model_identity_resolve_test.go)
- `time` — [modelcaps.go](file://internal/app/modelcaps.go)

### 来自其他分组的调用

- I1 · `ChatRequestToAnthropic` 在 [anthropic.go L233](file://internal/app/anthropic.go#L233) 调用 `toFloat`，目标定义见 [modelmeta.go L206](file://internal/app/modelmeta.go#L206)。
- I2 · `BuildAttemptRequest` 在 [attempt_build.go L35](file://internal/app/attempt_build.go#L35) 调用 `ResolveModelIdentity`，目标定义见 [model_identity_resolve.go L60](file://internal/app/model_identity_resolve.go#L60)。
- I3 · `prepareForAttempt` 在 [attempt_build.go L87](file://internal/app/attempt_build.go#L87) 调用 `UpstreamModelNameOf`，目标定义见 [model_identity_resolve.go L132](file://internal/app/model_identity_resolve.go#L132)。
- I4 · `EloToScore` 在 [codingref.go L75](file://internal/app/codingref.go#L75) 调用 `clampInt`，目标定义见 [modelmeta.go L222](file://internal/app/modelmeta.go#L222)。
- I5 · `RefScoreCombined` 在 [codingref.go L82](file://internal/app/codingref.go#L82) 调用 `clampInt`，目标定义见 [modelmeta.go L222](file://internal/app/modelmeta.go#L222)。
- I6 · `FetchOpenRouterCatalog` 在 [codingref_fetch.go L64](file://internal/app/codingref_fetch.go#L64) 调用 `toFloat`，目标定义见 [modelmeta.go L206](file://internal/app/modelmeta.go#L206)。


**章节来源** [model_identity.go](file://internal/app/model_identity.go)、[modelcaps.go](file://internal/app/modelcaps.go)、[modelmeta_cache.go](file://internal/app/modelmeta_cache.go)

## 性能考虑

在本范围发出的调用边中，`intOf` 被指向 19 次，定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L132](file://internal/app/tiers.go#L132)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [model_identity.go](file://internal/app/model_identity.go)、[model_identity_resolve.go](file://internal/app/model_identity_resolve.go)、[model_identity_resolve_test.go](file://internal/app/model_identity_resolve_test.go)
