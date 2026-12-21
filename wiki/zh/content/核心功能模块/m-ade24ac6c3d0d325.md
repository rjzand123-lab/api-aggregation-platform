# `internal/app · 29`

<cite>
**本文引用的文件**

- [moderation_normalize_helper.go](file://internal/app/moderation_normalize_helper.go)
- [moderation_payload.go](file://internal/app/moderation_payload.go)
- [moderation_payload_merge.go](file://internal/app/moderation_payload_merge.go)
- [moderation_pending.go](file://internal/app/moderation_pending.go)
- [moderation_pending_sse.go](file://internal/app/moderation_pending_sse.go)
- [moderation_read.go](file://internal/app/moderation_read.go)
- [moderation_records.go](file://internal/app/moderation_records.go)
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

`internal/app · 29` 覆盖 12 个文件，共 1349 行，其中按路径识别的测试文件有 5 个。文件类型分布为 go 12 个。图谱记录了 47 个符号定义和 83 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)、[moderation_normalize_helper.go](file://internal/app/moderation_normalize_helper.go)、[moderation_normalize_helper_test.go](file://internal/app/moderation_normalize_helper_test.go)

## 核心组件

### 文件自述（首行摘录）

- [moderation_normalize_helper.go L1](file://internal/app/moderation_normalize_helper.go#L1) · `内容安全归一化的统一入口：一段文本的匹配副本、隐藏字符检出（2026-12-12）。`
- [moderation_payload.go L1](file://internal/app/moderation_payload.go#L1) · `违规留证请求体的读取（2026-12-09）。`
- [moderation_payload_merge.go L1](file://internal/app/moderation_payload_merge.go#L1) · `违规留证请求体的落盘策略：同一会话只留最长的一份（2026-12-09）。`
- [moderation_pending.go L1](file://internal/app/moderation_pending.go#L1) · `挂起期间的提示文案：只描述状态，不给用户下结论。`
- [moderation_pending_sse.go L1](file://internal/app/moderation_pending_sse.go#L1) · `挂起提示的 SSE 帧拼装：只拼字节，不写 w、不 flush。`
- [moderation_read.go L1](file://internal/app/moderation_read.go#L1) · `违规留证的读取与统计（2026-12-09）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)（测试） | go · 137 | `TestModerationJudgeBlocksExplicit` [moderation_judge_test.go L24](file://internal/app/moderation_judge_test.go#L24)、`TestModerationJudgeBenignPasses` [moderation_judge_test.go L42](file://internal/app/moderation_judge_test.go#L42)、`TestModerationJudgeSkeletonCorpus` [moderation_judge_test.go L63](file://internal/app/moderation_judge_test.go#L63)、`TestModerationJudgeRealTrafficNoBlock` [moderation_judge_test.go L89](file://internal/app/moderation_judge_test.go#L89) |
| [moderation_normalize_helper.go](file://internal/app/moderation_normalize_helper.go) | go · 96 | `ModerationNormFormsOf` [moderation_normalize_helper.go L20](file://internal/app/moderation_normalize_helper.go#L20)、`ModerationNormTagCharCount` [moderation_normalize_helper.go L40](file://internal/app/moderation_normalize_helper.go#L40)、`ModerationNormStripTagChars` [moderation_normalize_helper.go L54](file://internal/app/moderation_normalize_helper.go#L54)、`ModerationNormZeroWidthPositions` [moderation_normalize_helper.go L74](file://internal/app/moderation_normalize_helper.go#L74) |
| [moderation_normalize_helper_test.go](file://internal/app/moderation_normalize_helper_test.go)（测试） | go · 138 | `TestModerationNormTagCharCount` [moderation_normalize_helper_test.go L11](file://internal/app/moderation_normalize_helper_test.go#L11)、`TestModerationNormStripTagChars` [moderation_normalize_helper_test.go L35](file://internal/app/moderation_normalize_helper_test.go#L35)、`TestModerationNormZeroWidthPositions` [moderation_normalize_helper_test.go L52](file://internal/app/moderation_normalize_helper_test.go#L52)、`TestModerationNormFormsOf` [moderation_normalize_helper_test.go L87](file://internal/app/moderation_normalize_helper_test.go#L87) |
| [moderation_payload.go](file://internal/app/moderation_payload.go) | go · 99 | `moderationReadRelFile` [moderation_payload.go L19](file://internal/app/moderation_payload.go#L19)、`ModerationPayloadRead` [moderation_payload.go L62](file://internal/app/moderation_payload.go#L62)、`validModerationDay` [moderation_payload.go L67](file://internal/app/moderation_payload.go#L67)、`validModerationReqName` [moderation_payload.go L86](file://internal/app/moderation_payload.go#L86) |
| [moderation_payload_merge.go](file://internal/app/moderation_payload_merge.go) | go · 171 | `moderationSessionTag` [moderation_payload_merge.go L48](file://internal/app/moderation_payload_merge.go#L48)、`moderationSavePayload` [moderation_payload_merge.go L72](file://internal/app/moderation_payload_merge.go#L72)、`moderationPayloadsWithTag` [moderation_payload_merge.go L111](file://internal/app/moderation_payload_merge.go#L111)、`ModerationPayloadTagOf` [moderation_payload_merge.go L128](file://internal/app/moderation_payload_merge.go#L128) |
| [moderation_payload_test.go](file://internal/app/moderation_payload_test.go)（测试） | go · 47 | `TestModerationPayloadRead` [moderation_payload_test.go L15](file://internal/app/moderation_payload_test.go#L15) |
| [moderation_pending.go](file://internal/app/moderation_pending.go) | go · 58 | `ModerationPendingText` [moderation_pending.go L31](file://internal/app/moderation_pending.go#L31)、`SetModerationPendingText` [moderation_pending.go L42](file://internal/app/moderation_pending.go#L42)、`ModerationPendingReasonText` [moderation_pending.go L50](file://internal/app/moderation_pending.go#L50) |
| [moderation_pending_sse.go](file://internal/app/moderation_pending_sse.go) | go · 68 | `ModerationPendingSSE` [moderation_pending_sse.go L23](file://internal/app/moderation_pending_sse.go#L23)、`ModerationPendingAnthropicSSE` [moderation_pending_sse.go L46](file://internal/app/moderation_pending_sse.go#L46) |
| [moderation_pending_test.go](file://internal/app/moderation_pending_test.go)（测试） | go · 160 | `assertModerationPendingTextClean` [moderation_pending_test.go L18](file://internal/app/moderation_pending_test.go#L18)、`TestModerationPendingTextClean` [moderation_pending_test.go L31](file://internal/app/moderation_pending_test.go#L31)、`TestModerationPendingReasonTextClean` [moderation_pending_test.go L50](file://internal/app/moderation_pending_test.go#L50)、`TestModerationPendingSSEShape` [moderation_pending_test.go L62](file://internal/app/moderation_pending_test.go#L62) |
| [moderation_read.go](file://internal/app/moderation_read.go) | go · 67 | `ModerationLogTail` [moderation_read.go L18](file://internal/app/moderation_read.go#L18)、`ModerationStats` [moderation_read.go L54](file://internal/app/moderation_read.go#L54) |
| [moderation_records.go](file://internal/app/moderation_records.go) | go · 213 | `ModerationParseRecords` [moderation_records.go L92](file://internal/app/moderation_records.go#L92)、`groupKey` [moderation_records.go L112](file://internal/app/moderation_records.go#L112)、`ModerationGroupRecords` [moderation_records.go L126](file://internal/app/moderation_records.go#L126)、`ModerationGroupStats` [moderation_records.go L190](file://internal/app/moderation_records.go#L190) |
| [moderation_records_test.go](file://internal/app/moderation_records_test.go)（测试） | go · 95 | `TestModerationGroupRecords` [moderation_records_test.go L18](file://internal/app/moderation_records_test.go#L18)、`TestModerationGroupStats` [moderation_records_test.go L55](file://internal/app/moderation_records_test.go#L55)、`TestModerationBlockedOnly` [moderation_records_test.go L74](file://internal/app/moderation_records_test.go#L74)、`TestModerationParseRecords` [moderation_records_test.go L87](file://internal/app/moderation_records_test.go#L87) |


**章节来源** [moderation_normalize_helper.go L1](file://internal/app/moderation_normalize_helper.go#L1)、[moderation_payload.go L1](file://internal/app/moderation_payload.go#L1)、[moderation_payload_merge.go L1](file://internal/app/moderation_payload_merge.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["ModerationNormFormsOf · moderation_normalize_helper.go L20"]
 N2["squashText · moderation_rules_norm.go L99"]
 N1 -->|L24| N2
 N3["ModerationNormStripTagChars · moderation_normalize_helper.go L54"]
 N4["ModerationNormTagCharCount · moderation_normalize_helper.go L40"]
 N3 -->|L55| N4
 N5["ModerationNormZeroWidthPositions · moderation_normalize_helper.go L74"]
 N6["isModerationZeroWidth · moderation_normalize_helper.go L90"]
 N5 -->|L81| N6
 N7["moderationReadRelFile · moderation_payload.go L19"]
 N8["validModerationDay · moderation_payload.go L67"]
 N7 -->|L36| N8
 N9["ModerationPayloadRead · moderation_payload.go L62"]
 N9 -->|L63| N7
 N10["moderationSavePayload · moderation_payload_merge.go L72"]
 N11["ModerationRoot · moderation_enforce.go L60"]
 N10 -->|L73| N11
 N12["ModerationPayloadAlias · moderation_payload_merge.go L157"]
 N13["moderationDayOf · moderation_retention.go L222"]
 N12 -->|L158| N13
 N14["ModerationPendingSSE · moderation_pending_sse.go L23"]
 N15["randomHex · trae.go L746"]
 N14 -->|L26| N15
```

**图表来源** [moderation_normalize_helper.go L24](file://internal/app/moderation_normalize_helper.go#L24)、[moderation_normalize_helper.go L55](file://internal/app/moderation_normalize_helper.go#L55)、[moderation_normalize_helper.go L81](file://internal/app/moderation_normalize_helper.go#L81)、[moderation_payload.go L36](file://internal/app/moderation_payload.go#L36)、[moderation_payload.go L63](file://internal/app/moderation_payload.go#L63)、[moderation_payload_merge.go L73](file://internal/app/moderation_payload_merge.go#L73)、[moderation_payload_merge.go L158](file://internal/app/moderation_payload_merge.go#L158)、[moderation_pending_sse.go L26](file://internal/app/moderation_pending_sse.go#L26)


**章节来源** [moderation_normalize_helper.go L24](file://internal/app/moderation_normalize_helper.go#L24)、[moderation_payload.go L36](file://internal/app/moderation_payload.go#L36)、[moderation_payload_merge.go L73](file://internal/app/moderation_payload_merge.go#L73)

## 详细分析

从本组文件可追踪到 8 个其他分组，另有 30 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `ModerationPayloadRead` 到 `validModerationDay`

1. `ModerationPayloadRead` [moderation_payload.go L62](file://internal/app/moderation_payload.go#L62)。接收者 `*App`。签名 `func(rel string) (string, bool)`。调用见 `return a.moderationReadRelFile(rel, moderationPayloadMax, validModerationReqName)`。
2. `moderationReadRelFile` [moderation_payload.go L19](file://internal/app/moderation_payload.go#L19)。接收者 `*App`。签名 `func(rel string, maxSize int64, validName func(string) bool) (string, bool)`。调用见 `validModerationDay(day)`。局部判断 `rel == "" || a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == ""` [moderation_payload.go L21](file://internal/app/moderation_payload.go#L21)，成立时执行 `return "", false` [moderation_payload.go L22](file://internal/app/moderation_payload.go#L22)。
3. `validModerationDay` [moderation_payload.go L67](file://internal/app/moderation_payload.go#L67)。签名 `func(s string) bool`。局部判断 `len(s) != 10` [moderation_payload.go L68](file://internal/app/moderation_payload.go#L68)，成立时执行 `return false` [moderation_payload.go L69](file://internal/app/moderation_payload.go#L69)。

```mermaid
flowchart TD
 F0["ModerationPayloadRead · moderation_payload.go L62"]
 F0 -->|调用 L63| F1["moderationReadRelFile · moderation_payload.go L19"]
 F1 -->|调用 L36| F2["validModerationDay · moderation_payload.go L67"]
```

**图表来源** [moderation_payload.go L63](file://internal/app/moderation_payload.go#L63)、[moderation_payload.go L36](file://internal/app/moderation_payload.go#L36)

- E1 · `ModerationNormFormsOf` 在 [moderation_normalize_helper.go L24](file://internal/app/moderation_normalize_helper.go#L24) 调用 `squashText`，目标定义见 [moderation_rules_norm.go L99](file://internal/app/moderation_rules_norm.go#L99)。
- E2 · `ModerationNormStripTagChars` 在 [moderation_normalize_helper.go L55](file://internal/app/moderation_normalize_helper.go#L55) 调用 `ModerationNormTagCharCount`，目标定义见 [moderation_normalize_helper.go L40](file://internal/app/moderation_normalize_helper.go#L40)。
- E3 · `ModerationNormZeroWidthPositions` 在 [moderation_normalize_helper.go L81](file://internal/app/moderation_normalize_helper.go#L81) 调用 `isModerationZeroWidth`，目标定义见 [moderation_normalize_helper.go L90](file://internal/app/moderation_normalize_helper.go#L90)。
- E4 · `moderationReadRelFile` 在 [moderation_payload.go L36](file://internal/app/moderation_payload.go#L36) 调用 `validModerationDay`，目标定义见 [moderation_payload.go L67](file://internal/app/moderation_payload.go#L67)。
- E5 · `ModerationPayloadRead` 在 [moderation_payload.go L63](file://internal/app/moderation_payload.go#L63) 调用 `moderationReadRelFile`，目标定义见 [moderation_payload.go L19](file://internal/app/moderation_payload.go#L19)。
- E6 · `moderationSavePayload` 在 [moderation_payload_merge.go L73](file://internal/app/moderation_payload_merge.go#L73) 调用 `ModerationRoot`，目标定义见 [moderation_enforce.go L60](file://internal/app/moderation_enforce.go#L60)。
- E7 · `ModerationPayloadAlias` 在 [moderation_payload_merge.go L158](file://internal/app/moderation_payload_merge.go#L158) 调用 `moderationDayOf`，目标定义见 [moderation_retention.go L222](file://internal/app/moderation_retention.go#L222)。
- E8 · `ModerationPendingSSE` 在 [moderation_pending_sse.go L26](file://internal/app/moderation_pending_sse.go#L26) 调用 `randomHex`，目标定义见 [trae.go L746](file://internal/app/trae.go#L746)。
- E9 · `ModerationPendingAnthropicSSE` 在 [moderation_pending_sse.go L57](file://internal/app/moderation_pending_sse.go#L57) 调用 `mustJSONLine`，目标定义见 [trae_stream.go L265](file://internal/app/trae_stream.go#L265)。
- E10 · `ModerationLogTail` 在 [moderation_read.go L27](file://internal/app/moderation_read.go#L27) 调用 `moderationDayDirs`，目标定义见 [moderation_retention.go L69](file://internal/app/moderation_retention.go#L69)。
- E11 · `ModerationStats` 在 [moderation_read.go L55](file://internal/app/moderation_read.go#L55) 调用 `ModerationLogTail`，目标定义见 [moderation_read.go L18](file://internal/app/moderation_read.go#L18)。
- E12 · `groupKey` 在 [moderation_records.go L119](file://internal/app/moderation_records.go#L119) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `ModerationNormStripTagChars` 在 [moderation_normalize_helper.go L55](file://internal/app/moderation_normalize_helper.go#L55) 判断 `ModerationNormTagCharCount(s) == 0`。该分支执行 `return s`，见 [moderation_normalize_helper.go L56](file://internal/app/moderation_normalize_helper.go#L56)。
- `moderationReadRelFile` 在 [moderation_payload.go L21](file://internal/app/moderation_payload.go#L21) 判断 `rel == "" || a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == ""`。该分支执行 `return "", false`，见 [moderation_payload.go L22](file://internal/app/moderation_payload.go#L22)。
- `moderationSessionTag` 在 [moderation_payload_merge.go L50](file://internal/app/moderation_payload_merge.go#L50) 判断 `s == ""`。该分支执行 `return moderationNoSession`，见 [moderation_payload_merge.go L51](file://internal/app/moderation_payload_merge.go#L51)。
- `ModerationPendingReasonText` 在 [moderation_pending.go L51](file://internal/app/moderation_pending.go#L51) 判断 `risky`。该分支执行 `return moderationPendingReasonRisky`，见 [moderation_pending.go L52](file://internal/app/moderation_pending.go#L52)。
- `ModerationNormZeroWidthPositions` 在 [moderation_normalize_helper.go L75](file://internal/app/moderation_normalize_helper.go#L75) 判断 `!strings.ContainsFunc(s, isModerationZeroWidth)`。该分支执行 `return nil`，见 [moderation_normalize_helper.go L76](file://internal/app/moderation_normalize_helper.go#L76)。
- `moderationReadRelFile` 在 [moderation_payload.go L32](file://internal/app/moderation_payload.go#L32) 判断 `len(parts) != 2`。该分支执行 `return "", false`，见 [moderation_payload.go L33](file://internal/app/moderation_payload.go#L33)。
- `moderationSessionTag` 在 [moderation_payload_merge.go L62](file://internal/app/moderation_payload_merge.go#L62) 判断 `len(out) == 0`。该分支执行 `return moderationNoSession`，见 [moderation_payload_merge.go L63](file://internal/app/moderation_payload_merge.go#L63)。
- `moderationReadRelFile` 在 [moderation_payload.go L36](file://internal/app/moderation_payload.go#L36) 判断 `!validModerationDay(day) || !validName(name)`。该分支执行 `return "", false`，见 [moderation_payload.go L37](file://internal/app/moderation_payload.go#L37)。
- `moderationSavePayload` 在 [moderation_payload_merge.go L88](file://internal/app/moderation_payload_merge.go#L88) 判断 `tag == moderationNoSession`。该分支执行 `return rel`，见 [moderation_payload_merge.go L89](file://internal/app/moderation_payload_merge.go#L89)。
- `moderationReadRelFile` 在 [moderation_payload.go L44](file://internal/app/moderation_payload.go#L44) 判断 `cleanP != cleanRoot && !strings.HasPrefix(cleanP, cleanRoot+string(filepath.Separator))`。该分支执行 `return "", false`，见 [moderation_payload.go L45](file://internal/app/moderation_payload.go#L45)。
- `moderationPayloadsWithTag` 在 [moderation_payload_merge.go L113](file://internal/app/moderation_payload_merge.go#L113) 判断 `err != nil`。该分支执行 `return nil`，见 [moderation_payload_merge.go L114](file://internal/app/moderation_payload_merge.go#L114)。
- `moderationReadRelFile` 在 [moderation_payload.go L48](file://internal/app/moderation_payload.go#L48) 判断 `err != nil || st.IsDir() || st.Size() > maxSize`。该分支执行 `return "", false`，见 [moderation_payload.go L49](file://internal/app/moderation_payload.go#L49)。


**章节来源** [moderation_payload.go L62](file://internal/app/moderation_payload.go#L62)、[moderation_normalize_helper.go L24](file://internal/app/moderation_normalize_helper.go#L24)、[moderation_rules_norm.go L99](file://internal/app/moderation_rules_norm.go#L99)

## 依赖分析

实际读到 10 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `aiapigo/internal/config` — [moderation_payload_test.go](file://internal/app/moderation_payload_test.go)
- `encoding/json` — [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)
- `log` — [moderation_payload_merge.go](file://internal/app/moderation_payload_merge.go)
- `os` — [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)
- `path/filepath` — [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)
- `sort` — [moderation_records.go](file://internal/app/moderation_records.go)
- `strings` — [moderation_normalize_helper.go](file://internal/app/moderation_normalize_helper.go)
- `testing` — [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)
- `time` — [moderation_pending_sse.go](file://internal/app/moderation_pending_sse.go)
- `unicode/utf8` — [moderation_normalize_helper_test.go](file://internal/app/moderation_normalize_helper_test.go)

### 来自其他分组的调用

- I1 · `ModerationSave` 在 [moderation_enforce.go L85](file://internal/app/moderation_enforce.go#L85) 调用 `moderationSavePayload`，目标定义见 [moderation_payload_merge.go L72](file://internal/app/moderation_payload_merge.go#L72)。
- I2 · `ModerationCheckInvisible` 在 [moderation_invisible.go L22](file://internal/app/moderation_invisible.go#L22) 调用 `ModerationNormTagCharCount`，目标定义见 [moderation_normalize_helper.go L40](file://internal/app/moderation_normalize_helper.go#L40)。
- I3 · `countInWordZeroWidth` 在 [moderation_invisible.go L36](file://internal/app/moderation_invisible.go#L36) 调用 `ModerationNormZeroWidthPositions`，目标定义见 [moderation_normalize_helper.go L74](file://internal/app/moderation_normalize_helper.go#L74)。
- I4 · `isModerationInvisibleRune` 在 [moderation_invisible.go L113](file://internal/app/moderation_invisible.go#L113) 调用 `isModerationZeroWidth`，目标定义见 [moderation_normalize_helper.go L90](file://internal/app/moderation_normalize_helper.go#L90)。
- I5 · `moderationDayDirs` 在 [moderation_retention.go L79](file://internal/app/moderation_retention.go#L79) 调用 `validModerationDay`，目标定义见 [moderation_payload.go L67](file://internal/app/moderation_payload.go#L67)。
- I6 · `moderationSessionPayloads` 在 [moderation_retention.go L206](file://internal/app/moderation_retention.go#L206) 调用 `ModerationParseRecords`，目标定义见 [moderation_records.go L92](file://internal/app/moderation_records.go#L92)。


**章节来源** [moderation_payload_test.go](file://internal/app/moderation_payload_test.go)、[moderation_judge_test.go](file://internal/app/moderation_judge_test.go)、[moderation_payload_merge.go](file://internal/app/moderation_payload_merge.go)

## 性能考虑

在本范围发出的调用边中，`ModerationRoot` 被指向 6 次，定义见 [moderation_enforce.go L60](file://internal/app/moderation_enforce.go#L60)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [moderation_enforce.go L60](file://internal/app/moderation_enforce.go#L60)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [moderation_judge_test.go](file://internal/app/moderation_judge_test.go)、[moderation_normalize_helper.go](file://internal/app/moderation_normalize_helper.go)、[moderation_normalize_helper_test.go](file://internal/app/moderation_normalize_helper_test.go)
