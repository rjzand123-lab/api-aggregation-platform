# `internal/app · 58`

<cite>
**本文引用的文件**

- [stream_frames.go](file://internal/app/stream_frames.go)
- [stream_limits.go](file://internal/app/stream_limits.go)
- [stream_overdraft.go](file://internal/app/stream_overdraft.go)
- [stream_overdraft_write.go](file://internal/app/stream_overdraft_write.go)
- [stream_parse.go](file://internal/app/stream_parse.go)
- [strutil.go](file://internal/app/strutil.go)
- [tablestats.go](file://internal/app/tablestats.go)
- [tablestats_sql.go](file://internal/app/tablestats_sql.go)
- [tablestats_sqlscan.go](file://internal/app/tablestats_sqlscan.go)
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

`internal/app · 58` 覆盖 12 个文件，共 1568 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 12 个。图谱记录了 74 个符号定义和 120 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)、[stream_frames.go](file://internal/app/stream_frames.go)、[stream_limits.go](file://internal/app/stream_limits.go)

## 核心组件

### 文件自述（首行摘录）

- [stream_frames.go L1](file://internal/app/stream_frames.go#L1) · `流式帧工具：chat SSE 的扫描、末帧合成`
- [stream_overdraft.go L1](file://internal/app/stream_overdraft.go#L1) · `流式透支掐断：余额耗尽后还能输出多少、以及到点怎么收尾。`
- [stream_overdraft_write.go L1](file://internal/app/stream_overdraft_write.go#L1) · `流式输出的唯一写入口：把「透支掐断」这件横切的事收在一处。`
- [stream_parse.go L1](file://internal/app/stream_parse.go#L1) · `流式帧单次解析（2026-12-07 审查 #5）。`
- [strutil.go L1](file://internal/app/strutil.go#L1) · `通用字符串工具（跨包共享的唯一实现）。`
- [tablestats.go L1](file://internal/app/tablestats.go#L1) · `数据表访问频率统计（只读，2026-12-06）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)（测试） | go · 155 | `newStreamSpy` [stream_firstbyte_test.go L32](file://internal/app/stream_firstbyte_test.go#L32)、`Header` [stream_firstbyte_test.go L34](file://internal/app/stream_firstbyte_test.go#L34)、`WriteHeader` [stream_firstbyte_test.go L36](file://internal/app/stream_firstbyte_test.go#L36)、`Write` [stream_firstbyte_test.go L44](file://internal/app/stream_firstbyte_test.go#L44) |
| [stream_frames.go](file://internal/app/stream_frames.go) | go · 168 | `scanChatFrames` [stream_frames.go L43](file://internal/app/stream_frames.go#L43)、`ChatFinalChunk` [stream_frames.go L109](file://internal/app/stream_frames.go#L109)、`ChatFinalChunkWithReason` [stream_frames.go L124](file://internal/app/stream_frames.go#L124) |
| [stream_limits.go](file://internal/app/stream_limits.go) | go · 59 | `doubaoBufOverflow` [stream_limits.go L20](file://internal/app/stream_limits.go#L20)、`qoderBufOverflow` [stream_limits.go L32](file://internal/app/stream_limits.go#L32)、`geminiBufOverflow` [stream_limits.go L48](file://internal/app/stream_limits.go#L48) |
| [stream_overdraft.go](file://internal/app/stream_overdraft.go) | go · 169 | `outputTokensPerChar` [stream_overdraft.go L62](file://internal/app/stream_overdraft.go#L62)、`StreamCharLimit` [stream_overdraft.go L72](file://internal/app/stream_overdraft.go#L72)、`NewStreamGuard` [stream_overdraft.go L94](file://internal/app/stream_overdraft.go#L94)、`Limit` [stream_overdraft.go L106](file://internal/app/stream_overdraft.go#L106) |
| [stream_overdraft_pipe_test.go](file://internal/app/stream_overdraft_pipe_test.go)（测试） | go · 127 | `sseBody` [stream_overdraft_pipe_test.go L19](file://internal/app/stream_overdraft_pipe_test.go#L19)、`chatDelta` [stream_overdraft_pipe_test.go L29](file://internal/app/stream_overdraft_pipe_test.go#L29)、`runPipe` [stream_overdraft_pipe_test.go L34](file://internal/app/stream_overdraft_pipe_test.go#L34)、`TestPipeStreamNoGuardUnchanged` [stream_overdraft_pipe_test.go L48](file://internal/app/stream_overdraft_pipe_test.go#L48) |
| [stream_overdraft_test.go](file://internal/app/stream_overdraft_test.go)（测试） | go · 161 | `TestBalanceFloor` [stream_overdraft_test.go L15](file://internal/app/stream_overdraft_test.go#L15)、`TestOutputTokensPerCharUpperBound` [stream_overdraft_test.go L33](file://internal/app/stream_overdraft_test.go#L33)、`TestStreamCharLimit` [stream_overdraft_test.go L47](file://internal/app/stream_overdraft_test.go#L47)、`TestNewStreamGuardOnlyWhenExhausted` [stream_overdraft_test.go L75](file://internal/app/stream_overdraft_test.go#L75) |
| [stream_overdraft_write.go](file://internal/app/stream_overdraft_write.go) | go · 117 | `newStreamWriter` [stream_overdraft_write.go L35](file://internal/app/stream_overdraft_write.go#L35)、`StreamRespHeaders` [stream_overdraft_write.go L51](file://internal/app/stream_overdraft_write.go#L51)、`ensureStreamHeaders` [stream_overdraft_write.go L56](file://internal/app/stream_overdraft_write.go#L56)、`write` [stream_overdraft_write.go L72](file://internal/app/stream_overdraft_write.go#L72) |
| [stream_parse.go](file://internal/app/stream_parse.go) | go · 52 | `parseChatFrame` [stream_parse.go L16](file://internal/app/stream_parse.go#L16) |
| [strutil.go](file://internal/app/strutil.go) | go · 46 | `TruncRunes` [strutil.go L18](file://internal/app/strutil.go#L18)、`TruncRunesEllipsis` [strutil.go L30](file://internal/app/strutil.go#L30)、`OrDefault` [strutil.go L41](file://internal/app/strutil.go#L41) |
| [tablestats.go](file://internal/app/tablestats.go) | go · 138 | `EnableTableStats` [tablestats.go L53](file://internal/app/tablestats.go#L53)、`record` [tablestats.go L63](file://internal/app/tablestats.go#L63)、`hit` [tablestats.go L77](file://internal/app/tablestats.go#L77)、`snapshot` [tablestats.go L102](file://internal/app/tablestats.go#L102) |
| [tablestats_sql.go](file://internal/app/tablestats_sql.go) | go · 196 | `forEachTable` [tablestats_sql.go L70](file://internal/app/tablestats_sql.go#L70)、`step` [tablestats_sql.go L82](file://internal/app/tablestats_sql.go#L82)、`word` [tablestats_sql.go L120](file://internal/app/tablestats_sql.go#L120)、`table` [tablestats_sql.go L146](file://internal/app/tablestats_sql.go#L146) |
| [tablestats_sqlscan.go](file://internal/app/tablestats_sqlscan.go) | go · 180 | `kwOf` [tablestats_sqlscan.go L15](file://internal/app/tablestats_sqlscan.go#L15)、`kwStopOf` [tablestats_sqlscan.go L49](file://internal/app/tablestats_sqlscan.go#L49)、`eqFoldASCII` [tablestats_sqlscan.go L78](file://internal/app/tablestats_sqlscan.go#L78)、`isSQLIdentStart` [tablestats_sqlscan.go L94](file://internal/app/tablestats_sqlscan.go#L94) |


**章节来源** [stream_frames.go L1](file://internal/app/stream_frames.go#L1)、[stream_overdraft.go L1](file://internal/app/stream_overdraft.go#L1)、[stream_overdraft_write.go L1](file://internal/app/stream_overdraft_write.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["scanChatFrames · stream_frames.go L43"]
 N2["strOf · tiers.go L153"]
 N1 -->|L62| N2
 N3["ChatFinalChunk · stream_frames.go L109"]
 N4["ChatFinalChunkWithReason · stream_frames.go L124"]
 N3 -->|L110| N4
 N5["randomHex · trae.go L746"]
 N4 -->|L141| N5
 N6["outputTokensPerChar · stream_overdraft.go L62"]
 N7["EstTokensText · contextbudget.go L49"]
 N6 -->|L65| N7
 N8["StreamCharLimit · stream_overdraft.go L72"]
 N8 -->|L74| N6
 N9["NewStreamGuard · stream_overdraft.go L94"]
 N9 -->|L98| N8
 N10["Feed · stream_overdraft.go L119"]
 N11["StreamDelta · repetition_detect.go L92"]
 N10 -->|L126| N11
 N12["StreamOverdraftGuard · stream_overdraft.go L140"]
 N13["BillingUserID · billing.go L47"]
 N12 -->|L141| N13
```

**图表来源** [stream_frames.go L62](file://internal/app/stream_frames.go#L62)、[stream_frames.go L110](file://internal/app/stream_frames.go#L110)、[stream_frames.go L141](file://internal/app/stream_frames.go#L141)、[stream_overdraft.go L65](file://internal/app/stream_overdraft.go#L65)、[stream_overdraft.go L74](file://internal/app/stream_overdraft.go#L74)、[stream_overdraft.go L98](file://internal/app/stream_overdraft.go#L98)、[stream_overdraft.go L126](file://internal/app/stream_overdraft.go#L126)、[stream_overdraft.go L141](file://internal/app/stream_overdraft.go#L141)


**章节来源** [stream_frames.go L62](file://internal/app/stream_frames.go#L62)、[stream_overdraft.go L65](file://internal/app/stream_overdraft.go#L65)

## 详细分析

从本组文件可追踪到 10 个其他分组，另有 118 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `StreamOverdraftGuard` 到 `EstTokensText`

1. `StreamOverdraftGuard` [stream_overdraft.go L140](file://internal/app/stream_overdraft.go#L140)。接收者 `*App`。签名 `func(c *Client, sourceID int, model string) *StreamGuard`。调用 `NewStreamGuard`。局部判断 `c == nil || BillingUserID(c) <= 0` [stream_overdraft.go L141](file://internal/app/stream_overdraft.go#L141)，成立时执行 `return nil` [stream_overdraft.go L142](file://internal/app/stream_overdraft.go#L142)。
2. `NewStreamGuard` [stream_overdraft.go L94](file://internal/app/stream_overdraft.go#L94)。签名 `func(balanceYuan float64, price *PriceRule) *StreamGuard`。调用见 `limit := StreamCharLimit(price.Output)`。局部判断 `balanceYuan > 0 || price == nil` [stream_overdraft.go L95](file://internal/app/stream_overdraft.go#L95)，成立时执行 `return nil` [stream_overdraft.go L96](file://internal/app/stream_overdraft.go#L96)。
3. `StreamCharLimit` [stream_overdraft.go L72](file://internal/app/stream_overdraft.go#L72)。签名 `func(outPricePerMillion float64) int`。调用见 `perChar := outputTokensPerChar()`。局部判断 `perToken <= 0 || perChar <= 0` [stream_overdraft.go L75](file://internal/app/stream_overdraft.go#L75)，成立时执行 `return 0` [stream_overdraft.go L76](file://internal/app/stream_overdraft.go#L76)。
4. `outputTokensPerChar` [stream_overdraft.go L62](file://internal/app/stream_overdraft.go#L62)。签名 `func() float64`。调用见 `return float64(EstTokensText(text, nil)) / float64(sample)`。
5. `EstTokensText` [contextbudget.go L49](file://internal/app/contextbudget.go#L49)。目标定义位于本组之外。

```mermaid
flowchart TD
 F0["StreamOverdraftGuard · stream_overdraft.go L140"]
 F0 -->|调用 L147| F1["NewStreamGuard · stream_overdraft.go L94"]
 F1 -->|调用 L98| F2["StreamCharLimit · stream_overdraft.go L72"]
 F2 -->|调用 L74| F3["outputTokensPerChar · stream_overdraft.go L62"]
 F3 -->|调用 L65| F4["EstTokensText · contextbudget.go L49"]
```

**图表来源** [stream_overdraft.go L147](file://internal/app/stream_overdraft.go#L147)、[stream_overdraft.go L98](file://internal/app/stream_overdraft.go#L98)、[stream_overdraft.go L74](file://internal/app/stream_overdraft.go#L74)、[stream_overdraft.go L65](file://internal/app/stream_overdraft.go#L65)

- E1 · `scanChatFrames` 在 [stream_frames.go L62](file://internal/app/stream_frames.go#L62) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E2 · `ChatFinalChunk` 在 [stream_frames.go L110](file://internal/app/stream_frames.go#L110) 调用 `ChatFinalChunkWithReason`，目标定义见 [stream_frames.go L124](file://internal/app/stream_frames.go#L124)。
- E3 · `ChatFinalChunkWithReason` 在 [stream_frames.go L141](file://internal/app/stream_frames.go#L141) 调用 `randomHex`，目标定义见 [trae.go L746](file://internal/app/trae.go#L746)。
- E4 · `outputTokensPerChar` 在 [stream_overdraft.go L65](file://internal/app/stream_overdraft.go#L65) 调用 `EstTokensText`，目标定义见 [contextbudget.go L49](file://internal/app/contextbudget.go#L49)。
- E5 · `StreamCharLimit` 在 [stream_overdraft.go L74](file://internal/app/stream_overdraft.go#L74) 调用 `outputTokensPerChar`，目标定义见 [stream_overdraft.go L62](file://internal/app/stream_overdraft.go#L62)。
- E6 · `NewStreamGuard` 在 [stream_overdraft.go L98](file://internal/app/stream_overdraft.go#L98) 调用 `StreamCharLimit`，目标定义见 [stream_overdraft.go L72](file://internal/app/stream_overdraft.go#L72)。
- E7 · `Feed` 在 [stream_overdraft.go L126](file://internal/app/stream_overdraft.go#L126) 调用 `StreamDelta`，目标定义见 [repetition_detect.go L92](file://internal/app/repetition_detect.go#L92)。
- E8 · `StreamOverdraftGuard` 在 [stream_overdraft.go L141](file://internal/app/stream_overdraft.go#L141) 调用 `BillingUserID`，目标定义见 [billing.go L47](file://internal/app/billing.go#L47)。
- E9 · `OverdraftClientNote` 在 [stream_overdraft.go L157](file://internal/app/stream_overdraft.go#L157) 调用 `FmtMoney`，目标定义见 [billing.go L55](file://internal/app/billing.go#L55)。
- E10 · `overdraftAbort` 在 [stream_overdraft.go L168](file://internal/app/stream_overdraft.go#L168) 调用 `abortWithNote`，目标定义见 [repetition_abort.go L85](file://internal/app/repetition_abort.go#L85)。
- E11 · `write` 在 [stream_overdraft_write.go L76](file://internal/app/stream_overdraft_write.go#L76) 调用 `ensureStreamHeaders`，目标定义见 [stream_overdraft_write.go L56](file://internal/app/stream_overdraft_write.go#L56)。
- E12 · `feedUpstream` 在 [stream_overdraft_write.go L89](file://internal/app/stream_overdraft_write.go#L89) 调用 `Feed`，目标定义见 [stream_overdraft.go L119](file://internal/app/stream_overdraft.go#L119)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `doubaoBufOverflow` 在 [stream_limits.go L21](file://internal/app/stream_limits.go#L21) 判断 `len(c.buf)+len(chunk) <= streamMaxBufBytes`。该分支执行 `return false`，见 [stream_limits.go L22](file://internal/app/stream_limits.go#L22)。
- `StreamCharLimit` 在 [stream_overdraft.go L75](file://internal/app/stream_overdraft.go#L75) 判断 `perToken <= 0 || perChar <= 0`。该分支执行 `return 0`，见 [stream_overdraft.go L76](file://internal/app/stream_overdraft.go#L76)。
- `ensureStreamHeaders` 在 [stream_overdraft_write.go L57](file://internal/app/stream_overdraft_write.go#L57) 判断 `out.HeadersSent`。该分支执行 `return`，见 [stream_overdraft_write.go L58](file://internal/app/stream_overdraft_write.go#L58)。
- `parseChatFrame` 在 [stream_parse.go L18](file://internal/app/stream_parse.go#L18) 判断 `payload == ""`。该分支执行 `return res`，见 [stream_parse.go L19](file://internal/app/stream_parse.go#L19)。
- `TruncRunes` 在 [strutil.go L20](file://internal/app/strutil.go#L20) 判断 `len(r) <= max`。该分支执行 `return s`，见 [strutil.go L21](file://internal/app/strutil.go#L21)。
- `EnableTableStats` 在 [tablestats.go L54](file://internal/app/tablestats.go#L54) 判断 `db == nil`。该分支执行 `return`，见 [tablestats.go L55](file://internal/app/tablestats.go#L55)。
- `step` 在 [tablestats_sql.go L93](file://internal/app/tablestats_sql.go#L93) 判断 `i+1 < n && s.sql[i+1] == '-'`。该分支执行 `return skipSQLLine(s.sql, i)`，见 [tablestats_sql.go L94](file://internal/app/tablestats_sql.go#L94)。
- `eqFoldASCII` 在 [tablestats_sqlscan.go L79](file://internal/app/tablestats_sqlscan.go#L79) 判断 `len(w) != len(lit)`。该分支执行 `return false`，见 [tablestats_sqlscan.go L80](file://internal/app/tablestats_sqlscan.go#L80)。
- `qoderBufOverflow` 在 [stream_limits.go L33](file://internal/app/stream_limits.go#L33) 判断 `len(c.buf)+len(chunk) <= streamMaxBufBytes`。该分支执行 `return false`，见 [stream_limits.go L34](file://internal/app/stream_limits.go#L34)。
- `NewStreamGuard` 在 [stream_overdraft.go L95](file://internal/app/stream_overdraft.go#L95) 判断 `balanceYuan > 0 || price == nil`。该分支执行 `return nil`，见 [stream_overdraft.go L96](file://internal/app/stream_overdraft.go#L96)。
- `write` 在 [stream_overdraft_write.go L73](file://internal/app/stream_overdraft_write.go#L73) 判断 `s == "" || sw.stopped || !sw.out.ContentSeen`。该分支执行 `return`，见 [stream_overdraft_write.go L74](file://internal/app/stream_overdraft_write.go#L74)。
- `parseChatFrame` 在 [stream_parse.go L26](file://internal/app/stream_parse.go#L26) 判断 `json.Unmarshal([]byte(payload), &j) != nil`。该分支执行 `return res`，见 [stream_parse.go L27](file://internal/app/stream_parse.go#L27)。


**章节来源** [stream_overdraft.go L140](file://internal/app/stream_overdraft.go#L140)、[contextbudget.go L49](file://internal/app/contextbudget.go#L49)、[stream_frames.go L62](file://internal/app/stream_frames.go#L62)

## 依赖分析

实际读到 15 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `aiapigo/internal/mydb` — [tablestats.go](file://internal/app/tablestats.go)
- `bytes` — [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)
- `encoding/json` — [stream_frames.go](file://internal/app/stream_frames.go)
- `errors` — [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)
- `io` — [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)
- `log` — [stream_limits.go](file://internal/app/stream_limits.go)
- `math` — [stream_overdraft.go](file://internal/app/stream_overdraft.go)
- `net/http` — [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)
- `net/http/httptest` — [stream_overdraft_pipe_test.go](file://internal/app/stream_overdraft_pipe_test.go)
- `sort` — [tablestats.go](file://internal/app/tablestats.go)
- `strings` — [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)
- `sync` — [tablestats.go](file://internal/app/tablestats.go)

### 来自其他分组的调用

- I1 · `AuditWrite` 在 [auditlog.go L91](file://internal/app/auditlog.go#L91) 调用 `TruncRunes`，目标定义见 [strutil.go L18](file://internal/app/strutil.go#L18)。
- I2 · `AuditWrite` 在 [auditlog.go L105](file://internal/app/auditlog.go#L105) 调用 `TruncRunes`，目标定义见 [strutil.go L18](file://internal/app/strutil.go#L18)。
- I3 · `writePurchaseLogInTx` 在 [balancepurchase_debit.go L78](file://internal/app/balancepurchase_debit.go#L78) 调用 `TruncRunes`，目标定义见 [strutil.go L18](file://internal/app/strutil.go#L18)。
- I4 · `CheckinPenaltyLift` 在 [checkinpenalty.go L166](file://internal/app/checkinpenalty.go#L166) 调用 `TruncRunes`，目标定义见 [strutil.go L18](file://internal/app/strutil.go#L18)。
- I5 · `ResolveIPInfo` 在 [clientip_info.go L83](file://internal/app/clientip_info.go#L83) 调用 `TruncRunes`，目标定义见 [strutil.go L18](file://internal/app/strutil.go#L18)。
- I6 · `pipeDoubaoStream` 在 [doubao_pipe.go L29](file://internal/app/doubao_pipe.go#L29) 调用 `newStreamWriter`，目标定义见 [stream_overdraft_write.go L35](file://internal/app/stream_overdraft_write.go#L35)。


**章节来源** [tablestats.go](file://internal/app/tablestats.go)、[stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)、[stream_frames.go](file://internal/app/stream_frames.go)

## 性能考虑

在本范围发出的调用边中，`eqFoldASCII` 被指向 14 次，定义见 [tablestats_sqlscan.go L78](file://internal/app/tablestats_sqlscan.go#L78)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tablestats_sqlscan.go L78](file://internal/app/tablestats_sqlscan.go#L78)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [stream_firstbyte_test.go](file://internal/app/stream_firstbyte_test.go)、[stream_frames.go](file://internal/app/stream_frames.go)、[stream_limits.go](file://internal/app/stream_limits.go)
