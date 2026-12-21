# `internal/app · 12`

<cite>
**本文引用的文件**

- [doubao_stream.go](file://internal/app/doubao_stream.go)
- [doubao_stream_meta.go](file://internal/app/doubao_stream_meta.go)
- [dshsession.go](file://internal/app/dshsession.go)
- [effort.go](file://internal/app/effort.go)
- [effort_order.go](file://internal/app/effort_order.go)
- [extra_headers.go](file://internal/app/extra_headers.go)
- [failover.go](file://internal/app/failover.go)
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

`internal/app · 12` 覆盖 12 个文件，共 2240 行，其中按路径识别的测试文件有 5 个。文件类型分布为 go 12 个。图谱记录了 82 个符号定义和 190 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [doubao_stream.go](file://internal/app/doubao_stream.go)、[doubao_stream_meta.go](file://internal/app/doubao_stream_meta.go)、[doubao_test.go](file://internal/app/doubao_test.go)

## 核心组件

### 文件自述（首行摘录）

- [doubao_stream.go L1](file://internal/app/doubao_stream.go#L1) · `豆包：上游帧流 → OpenAI chat SSE 的转换器（protocol=doubao）。`
- [doubao_stream_meta.go L1](file://internal/app/doubao_stream_meta.go#L1) · `豆包流式转换器：错误诊断与用量估算（从 doubao_stream.go 拆出，`
- [dshsession.go L1](file://internal/app/dshsession.go#L1) · `dsh 会话头强制：认不出会话的 dsh 请求默认拒绝，除非用户明确接受随机分配。`
- [effort_order.go L1](file://internal/app/effort_order.go#L1) · `思考强度档位的工具函数（排序、就近取值）。`
- [extra_headers.go L1](file://internal/app/extra_headers.go#L1) · `源级自定义请求头（api_sources.extra_headers）的键名黑名单与保存期校验。`
- [failover.go L1](file://internal/app/failover.go#L1) · `故障切换与重试：重试常量、bindCtx 与 RateLimitCodes 判定（行为实现见 failover_part2~5）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [doubao_stream.go](file://internal/app/doubao_stream.go) | go · 211 | `NewDoubaoStreamConverter` [doubao_stream.go L57](file://internal/app/doubao_stream.go#L57)、`Feed` [doubao_stream.go L69](file://internal/app/doubao_stream.go#L69)、`handle` [doubao_stream.go L89](file://internal/app/doubao_stream.go#L89)、`flushDelta` [doubao_stream.go L139](file://internal/app/doubao_stream.go#L139) |
| [doubao_stream_meta.go](file://internal/app/doubao_stream_meta.go) | go · 66 | `SSEError` [doubao_stream_meta.go L11](file://internal/app/doubao_stream_meta.go#L11)、`Usage` [doubao_stream_meta.go L39](file://internal/app/doubao_stream_meta.go#L39)、`doubaoEstimateTokens` [doubao_stream_meta.go L52](file://internal/app/doubao_stream_meta.go#L52) |
| [doubao_test.go](file://internal/app/doubao_test.go)（测试） | go · 129 | `TestDoubaoParseFrames_ThreeLineFrames` [doubao_test.go L14](file://internal/app/doubao_test.go#L14)、`TestDoubaoParseFrames_KeepsIncompleteTail` [doubao_test.go L32](file://internal/app/doubao_test.go#L32)、`TestDoubaoParseFrames_MultiLineData` [doubao_test.go L43](file://internal/app/doubao_test.go#L43)、`TestDoubaoStream_FirstCharNotLost` [doubao_test.go L50](file://internal/app/doubao_test.go#L50) |
| [dshsession.go](file://internal/app/dshsession.go) | go · 123 | `IsDSHClient` [dshsession.go L44](file://internal/app/dshsession.go#L44)、`DSHSessionEnforced` [dshsession.go L49](file://internal/app/dshsession.go#L49)、`DSHSessionAccepted` [dshsession.go L56](file://internal/app/dshsession.go#L56)、`DSHSessionKeyRefuses` [dshsession.go L75](file://internal/app/dshsession.go#L75) |
| [dshsession_test.go](file://internal/app/dshsession_test.go)（测试） | go · 82 | `TestIsDSHClient` [dshsession_test.go L5](file://internal/app/dshsession_test.go#L5)、`TestNeedSessionID` [dshsession_test.go L23](file://internal/app/dshsession_test.go#L23)、`TestNeedSessionIDForSource` [dshsession_test.go L56](file://internal/app/dshsession_test.go#L56) |
| [effort.go](file://internal/app/effort.go) | go · 104 | `effortCanonical` [effort.go L14](file://internal/app/effort.go#L14)、`EffortUnion` [effort.go L50](file://internal/app/effort.go#L50) |
| [effort_levels_test.go](file://internal/app/effort_levels_test.go)（测试） | go · 93 | `TestEffortFromStringMinimalMax` [effort_levels_test.go L7](file://internal/app/effort_levels_test.go#L7)、`TestEffortOrderStrictIncreasing` [effort_levels_test.go L29](file://internal/app/effort_levels_test.go#L29)、`TestThinkingRenderMaxEmitsMax` [effort_levels_test.go L44](file://internal/app/effort_levels_test.go#L44)、`TestEffortCanonicalKeepsMinimalMax` [effort_levels_test.go L62](file://internal/app/effort_levels_test.go#L62) |
| [effort_order.go](file://internal/app/effort_order.go) | go · 80 | `effortSupported` [effort_order.go L7](file://internal/app/effort_order.go#L7)、`effortOrder` [effort_order.go L17](file://internal/app/effort_order.go#L17)、`nearestEffort` [effort_order.go L38](file://internal/app/effort_order.go#L38)、`absInt` [effort_order.go L54](file://internal/app/effort_order.go#L54) |
| [esttoken_test.go](file://internal/app/esttoken_test.go)（测试） | go · 104 | `TestEstTokensChineseNotUnderestimated` [esttoken_test.go L18](file://internal/app/esttoken_test.go#L18)、`TestEstTokensMatchesProductionCalibration` [esttoken_test.go L32](file://internal/app/esttoken_test.go#L32)、`TestEstTokensASCIICheap` [esttoken_test.go L51](file://internal/app/esttoken_test.go#L51)、`TestEstTokensMessageChineseContent` [esttoken_test.go L62](file://internal/app/esttoken_test.go#L62) |
| [extra_headers.go](file://internal/app/extra_headers.go) | go · 89 | `extraHeaderRejectReason` [extra_headers.go L52](file://internal/app/extra_headers.go#L52)、`ValidateExtraHeaders` [extra_headers.go L71](file://internal/app/extra_headers.go#L71)、`warnForbiddenExtraHeader` [extra_headers.go L84](file://internal/app/extra_headers.go#L84) |
| [extra_headers_test.go](file://internal/app/extra_headers_test.go)（测试） | go · 63 | `TestValidateExtraHeadersRejectsIdentityHeaders` [extra_headers_test.go L14](file://internal/app/extra_headers_test.go#L14)、`TestValidateExtraHeadersAllowsBusinessHeaders` [extra_headers_test.go L28](file://internal/app/extra_headers_test.go#L28)、`TestValidateExtraHeadersRejectsCRLF` [extra_headers_test.go L43](file://internal/app/extra_headers_test.go#L43)、`TestMergeExtraHeadersDropsForbidden` [extra_headers_test.go L51](file://internal/app/extra_headers_test.go#L51) |
| [failover.go](file://internal/app/failover.go) | go · 1096 | `FailoverMaxSources` [failover.go L186](file://internal/app/failover.go#L186)、`RateLimitCodes` [failover.go L198](file://internal/app/failover.go#L198)、`ProxyWithFailover` [failover.go L222](file://internal/app/failover.go#L222)、`buildAllFailedResult` [failover.go L270](file://internal/app/failover.go#L270) |


**章节来源** [doubao_stream.go L1](file://internal/app/doubao_stream.go#L1)、[doubao_stream_meta.go L1](file://internal/app/doubao_stream_meta.go#L1)、[dshsession.go L1](file://internal/app/dshsession.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["NewDoubaoStreamConverter · doubao_stream.go L57"]
 N2["randomHex · trae.go L746"]
 N1 -->|L59| N2
 N3["Feed · doubao_stream.go L69"]
 N4["doubaoBufOverflow · stream_limits.go L20"]
 N3 -->|L74| N4
 N5["handle · doubao_stream.go L89"]
 N6["doubaoJSON · doubao_block.go L205"]
 N5 -->|L90| N6
 N7["flushDelta · doubao_stream.go L139"]
 N8["chunk · doubao_stream.go L161"]
 N7 -->|L142| N8
 N9["SSEError · doubao_stream_meta.go L11"]
 N10["Itoa · numberutil.go L88"]
 N9 -->|L23| N10
 N11["Usage · doubao_stream_meta.go L39"]
 N12["doubaoEstimateTokens · doubao_stream_meta.go L52"]
 N11 -->|L44| N12
 N13["DSHSessionEnforced · dshsession.go L49"]
 N14["SettingInt · settings.go L60"]
 N13 -->|L50| N14
 N15["DSHSessionAccepted · dshsession.go L56"]
 N16["intOf · tiers.go L132"]
 N15 -->|L59| N16
```

**图表来源** [doubao_stream.go L59](file://internal/app/doubao_stream.go#L59)、[doubao_stream.go L74](file://internal/app/doubao_stream.go#L74)、[doubao_stream.go L90](file://internal/app/doubao_stream.go#L90)、[doubao_stream.go L142](file://internal/app/doubao_stream.go#L142)、[doubao_stream_meta.go L23](file://internal/app/doubao_stream_meta.go#L23)、[doubao_stream_meta.go L44](file://internal/app/doubao_stream_meta.go#L44)、[dshsession.go L50](file://internal/app/dshsession.go#L50)、[dshsession.go L59](file://internal/app/dshsession.go#L59)


**章节来源** [doubao_stream.go L59](file://internal/app/doubao_stream.go#L59)、[doubao_stream_meta.go L23](file://internal/app/doubao_stream_meta.go#L23)、[dshsession.go L50](file://internal/app/dshsession.go#L50)

## 详细分析

从本组文件可追踪到 26 个其他分组，另有 65 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `NeedSessionIDForSource` 到 `SettingInt`

1. `NeedSessionIDForSource` [dshsession.go L91](file://internal/app/dshsession.go#L91)。接收者 `*App`。签名 `func(src map[string]any, ua string, headers map[string]string, key map[string]any) bool`。调用见 `return a.NeedSessionID(ua, headers, key)`。局部判断 `!a.SessionAffinityEnabled(src)` [dshsession.go L92](file://internal/app/dshsession.go#L92)，成立时执行 `return false` [dshsession.go L93](file://internal/app/dshsession.go#L93)。
2. `NeedSessionID` [dshsession.go L102](file://internal/app/dshsession.go#L102)。接收者 `*App`。签名 `func(ua string, headers map[string]string, key map[string]any) bool`。调用见 `return !a.DSHSessionAccepted(key)`。局部判断 `!IsDSHClient(ua)` [dshsession.go L103](file://internal/app/dshsession.go#L103)，成立时执行 `return false` [dshsession.go L104](file://internal/app/dshsession.go#L104)。
3. `DSHSessionAccepted` [dshsession.go L56](file://internal/app/dshsession.go#L56)。接收者 `*App`。签名 `func(key map[string]any) bool`。调用见 `return !a.DSHSessionEnforced()`。
4. `DSHSessionEnforced` [dshsession.go L49](file://internal/app/dshsession.go#L49)。接收者 `*App`。签名 `func() bool`。调用见 `return a.SettingInt(SettingDSHSessionEnforce, 1) != 0`。
5. `SettingInt` [settings.go L60](file://internal/app/settings.go#L60)。目标定义位于本组之外。
- **变更影响** 若调整 `SettingInt`，还需检查 `FailoverMaxSources` 在 [failover.go L187](file://internal/app/failover.go#L187) 的调用。

```mermaid
flowchart TD
 F0["NeedSessionIDForSource · dshsession.go L91"]
 F0 -->|调用 L95| F1["NeedSessionID · dshsession.go L102"]
 F1 -->|调用 L112| F2["DSHSessionAccepted · dshsession.go L56"]
 F2 -->|调用 L67| F3["DSHSessionEnforced · dshsession.go L49"]
 F3 -->|调用 L50| F4["SettingInt · settings.go L60"]
```

**图表来源** [dshsession.go L95](file://internal/app/dshsession.go#L95)、[dshsession.go L112](file://internal/app/dshsession.go#L112)、[dshsession.go L67](file://internal/app/dshsession.go#L67)、[dshsession.go L50](file://internal/app/dshsession.go#L50)

- E1 · `NewDoubaoStreamConverter` 在 [doubao_stream.go L59](file://internal/app/doubao_stream.go#L59) 调用 `randomHex`，目标定义见 [trae.go L746](file://internal/app/trae.go#L746)。
- E2 · `Feed` 在 [doubao_stream.go L74](file://internal/app/doubao_stream.go#L74) 调用 `doubaoBufOverflow`，目标定义见 [stream_limits.go L20](file://internal/app/stream_limits.go#L20)。
- E3 · `handle` 在 [doubao_stream.go L90](file://internal/app/doubao_stream.go#L90) 调用 `doubaoJSON`，目标定义见 [doubao_block.go L205](file://internal/app/doubao_block.go#L205)。
- E4 · `flushDelta` 在 [doubao_stream.go L142](file://internal/app/doubao_stream.go#L142) 调用 `chunk`，目标定义见 [doubao_stream.go L161](file://internal/app/doubao_stream.go#L161)。
- E5 · `SSEError` 在 [doubao_stream_meta.go L23](file://internal/app/doubao_stream_meta.go#L23) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E6 · `Usage` 在 [doubao_stream_meta.go L44](file://internal/app/doubao_stream_meta.go#L44) 调用 `doubaoEstimateTokens`，目标定义见 [doubao_stream_meta.go L52](file://internal/app/doubao_stream_meta.go#L52)。
- E7 · `DSHSessionEnforced` 在 [dshsession.go L50](file://internal/app/dshsession.go#L50) 调用 `SettingInt`，目标定义见 [settings.go L60](file://internal/app/settings.go#L60)。
- E8 · `DSHSessionAccepted` 在 [dshsession.go L59](file://internal/app/dshsession.go#L59) 调用 `intOf`，目标定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。
- E9 · `NeedSessionIDForSource` 在 [dshsession.go L92](file://internal/app/dshsession.go#L92) 调用 `SessionAffinityEnabled`，目标定义见 [sessionbind.go L45](file://internal/app/sessionbind.go#L45)。
- E10 · `NeedSessionID` 在 [dshsession.go L103](file://internal/app/dshsession.go#L103) 调用 `IsDSHClient`，目标定义见 [dshsession.go L44](file://internal/app/dshsession.go#L44)。
- E11 · `EffortUnion` 在 [effort.go L52](file://internal/app/effort.go#L52) 调用 `ModelMetaAll`，目标定义见 [modelmeta.go L38](file://internal/app/modelmeta.go#L38)。
- E12 · `nearestEffort` 在 [effort_order.go L42](file://internal/app/effort_order.go#L42) 调用 `effortOrder`，目标定义见 [effort_order.go L17](file://internal/app/effort_order.go#L17)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `Feed` 在 [doubao_stream.go L70](file://internal/app/doubao_stream.go#L70) 判断 `c.finished`。该分支执行 `return ""`，见 [doubao_stream.go L71](file://internal/app/doubao_stream.go#L71)。
- `Usage` 在 [doubao_stream_meta.go L41](file://internal/app/doubao_stream_meta.go#L41) 判断 `out == ""`。该分支执行 `return nil`，见 [doubao_stream_meta.go L42](file://internal/app/doubao_stream_meta.go#L42)。
- `DSHSessionKeyRefuses` 在 [dshsession.go L76](file://internal/app/dshsession.go#L76) 判断 `key == nil`。该分支执行 `return false`，见 [dshsession.go L77](file://internal/app/dshsession.go#L77)。
- `effortSupported` 在 [effort_order.go L9](file://internal/app/effort_order.go#L9) 判断 `x == e`。该分支执行 `return true`，见 [effort_order.go L10](file://internal/app/effort_order.go#L10)。
- `FailoverMaxSources` 在 [failover.go L188](file://internal/app/failover.go#L188) 判断 `n < 1`。该分支执行 `return 1`，见 [failover.go L189](file://internal/app/failover.go#L189)。
- `Feed` 在 [doubao_stream.go L74](file://internal/app/doubao_stream.go#L74) 判断 `c.doubaoBufOverflow(chunk)`。该分支执行 `return ""`，见 [doubao_stream.go L75](file://internal/app/doubao_stream.go#L75)。
- `DSHSessionKeyRefuses` 在 [dshsession.go L80](file://internal/app/dshsession.go#L80) 判断 `!ok || v == nil`。该分支执行 `return false`，见 [dshsession.go L81](file://internal/app/dshsession.go#L81)。
- `nearestEffort` 在 [effort_order.go L39](file://internal/app/effort_order.go#L39) 判断 `len(list) == 0`。该分支执行 `return want`，见 [effort_order.go L40](file://internal/app/effort_order.go#L40)。
- `FailoverMaxSources` 在 [failover.go L191](file://internal/app/failover.go#L191) 判断 `n > 8`。该分支执行 `return 8`，见 [failover.go L192](file://internal/app/failover.go#L192)。
- `emitPending` 在 [doubao_stream.go L153](file://internal/app/doubao_stream.go#L153) 判断 `delta == ""`。该分支执行 `return ""`，见 [doubao_stream.go L154](file://internal/app/doubao_stream.go#L154)。
- `NeedSessionIDForSource` 在 [dshsession.go L92](file://internal/app/dshsession.go#L92) 判断 `!a.SessionAffinityEnabled(src)`。该分支执行 `return false`，见 [dshsession.go L93](file://internal/app/dshsession.go#L93)。
- `absInt` 在 [effort_order.go L55](file://internal/app/effort_order.go#L55) 判断 `v < 0`。该分支执行 `return -v`，见 [effort_order.go L56](file://internal/app/effort_order.go#L56)。


**章节来源** [dshsession.go L91](file://internal/app/dshsession.go#L91)、[settings.go L60](file://internal/app/settings.go#L60)、[failover.go L187](file://internal/app/failover.go#L187)

## 依赖分析

实际读到 9 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `aiapigo/internal/risk` — [failover.go](file://internal/app/failover.go)
- `context` — [failover.go](file://internal/app/failover.go)
- `encoding/json` — [doubao_stream.go](file://internal/app/doubao_stream.go)
- `io` — [doubao_test.go](file://internal/app/doubao_test.go)
- `log` — [extra_headers.go](file://internal/app/extra_headers.go)
- `strings` — [doubao_stream.go](file://internal/app/doubao_stream.go)
- `sync` — [extra_headers.go](file://internal/app/extra_headers.go)
- `testing` — [doubao_test.go](file://internal/app/doubao_test.go)
- `time` — [failover.go](file://internal/app/failover.go)

### 来自其他分组的调用

- I1 · `ctxOverflowTrimRetry` 在 [ctxtrim_retry.go L64](file://internal/app/ctxtrim_retry.go#L64) 调用 `attempt`，目标定义见 [failover.go L747](file://internal/app/failover.go#L747)。
- I2 · `DoubaoCompletionFromFrames` 在 [doubao_normalize.go L82](file://internal/app/doubao_normalize.go#L82) 调用 `doubaoEstimateTokens`，目标定义见 [doubao_stream_meta.go L52](file://internal/app/doubao_stream_meta.go#L52)。
- I3 · `pipeDoubaoStream` 在 [doubao_pipe.go L14](file://internal/app/doubao_pipe.go#L14) 调用 `NewDoubaoStreamConverter`，目标定义见 [doubao_stream.go L57](file://internal/app/doubao_stream.go#L57)。
- I4 · `pipeDoubaoStream` 在 [doubao_pipe.go L35](file://internal/app/doubao_pipe.go#L35) 调用 `Feed`，目标定义见 [doubao_stream.go L69](file://internal/app/doubao_stream.go#L69)。
- I5 · `pipeDoubaoStream` 在 [doubao_pipe.go L61](file://internal/app/doubao_pipe.go#L61) 调用 `SSEError`，目标定义见 [doubao_stream_meta.go L11](file://internal/app/doubao_stream_meta.go#L11)。
- I6 · `pipeDoubaoStream` 在 [doubao_pipe.go L66](file://internal/app/doubao_pipe.go#L66) 调用 `Finish`，目标定义见 [doubao_stream.go L183](file://internal/app/doubao_stream.go#L183)。


**章节来源** [failover.go](file://internal/app/failover.go)、[doubao_stream.go](file://internal/app/doubao_stream.go)、[doubao_test.go](file://internal/app/doubao_test.go)

## 性能考虑

在本范围发出的调用边中，`intOf` 被指向 14 次，定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L132](file://internal/app/tiers.go#L132)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [doubao_stream.go](file://internal/app/doubao_stream.go)、[doubao_stream_meta.go](file://internal/app/doubao_stream_meta.go)、[doubao_test.go](file://internal/app/doubao_test.go)
