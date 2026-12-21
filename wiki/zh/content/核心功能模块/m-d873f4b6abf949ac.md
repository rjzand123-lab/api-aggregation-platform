# `internal/app · 19`

<cite>
**本文引用的文件**

- [logging_rowvals.go](file://internal/app/logging_rowvals.go)
- [logging_rowwrite.go](file://internal/app/logging_rowwrite.go)
- [logging_util.go](file://internal/app/logging_util.go)
- [loginip.go](file://internal/app/loginip.go)
- [loginlogs.go](file://internal/app/loginlogs.go)
- [logretention.go](file://internal/app/logretention.go)
- [maxoutput_clamp.go](file://internal/app/maxoutput_clamp.go)
- [maxoutput_probe.go](file://internal/app/maxoutput_probe.go)
- [migrate.go](file://internal/app/migrate.go)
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

`internal/app · 19` 覆盖 12 个文件，共 1446 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 12 个。图谱记录了 41 个符号定义和 135 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [logging_pending_test.go](file://internal/app/logging_pending_test.go)、[logging_rowvals.go](file://internal/app/logging_rowvals.go)、[logging_rowwrite.go](file://internal/app/logging_rowwrite.go)

## 核心组件

### 文件自述（首行摘录）

- [logging_rowvals.go L1](file://internal/app/logging_rowvals.go#L1) · `请求日志行的列值与列顺序：INSERT 与 UPDATE 共用这一份。`
- [logging_rowwrite.go L1](file://internal/app/logging_rowwrite.go#L1) · `请求日志行的写入：INSERT（无占位行）与 UPDATE（补齐占位行）两条路径（2026-12-16）。`
- [logging_util.go L1](file://internal/app/logging_util.go#L1) · `本文件由 logging_part4.go 按职责拆分而来（原文件加完`
- [loginip.go L1](file://internal/app/loginip.go#L1) · `登录来源 IP 的记录与对比（2026-12-11 需求：登录 IP 要能看到）。`
- [loginlogs.go L1](file://internal/app/loginlogs.go#L1) · `登录日志落库（2026-12-15）：成功与失败都记，三列 IP 快照用于边缘节点判定失效时还原。`
- [maxoutput_clamp.go L1](file://internal/app/maxoutput_clamp.go#L1) · `输出上限（max_tokens）的封顶：让请求值不超过上游真实能给的量。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [logging_pending_test.go](file://internal/app/logging_pending_test.go)（测试） | go · 47 | `TestLogInsertSQLPlaceholderCount` [logging_pending_test.go L18](file://internal/app/logging_pending_test.go#L18)、`TestLogUpdateSQLListsEveryColumn` [logging_pending_test.go L28](file://internal/app/logging_pending_test.go#L28)、`TestLogRowValsMatchesColumns` [logging_pending_test.go L42](file://internal/app/logging_pending_test.go#L42) |
| [logging_rowvals.go](file://internal/app/logging_rowvals.go) | go · 70 | `logRowVals` [logging_rowvals.go L31](file://internal/app/logging_rowvals.go#L31) |
| [logging_rowwrite.go](file://internal/app/logging_rowwrite.go) | go · 47 | `logInsertSQL` [logging_rowwrite.go L10](file://internal/app/logging_rowwrite.go#L10)、`logUpdateSQL` [logging_rowwrite.go L24](file://internal/app/logging_rowwrite.go#L24)、`insertLogRow` [logging_rowwrite.go L33](file://internal/app/logging_rowwrite.go#L33)、`updateLogRow` [logging_rowwrite.go L41](file://internal/app/logging_rowwrite.go#L41) |
| [logging_util.go](file://internal/app/logging_util.go) | go · 59 | `minFloat` [logging_util.go L14](file://internal/app/logging_util.go#L14)、`maxFloat` [logging_util.go L21](file://internal/app/logging_util.go#L21)、`absFloat` [logging_util.go L28](file://internal/app/logging_util.go#L28)、`truncateUTF8` [logging_util.go L36](file://internal/app/logging_util.go#L36) |
| [loginip.go](file://internal/app/loginip.go) | go · 123 | `RecordLoginIP` [loginip.go L36](file://internal/app/loginip.go#L36)、`LoginIPChanged` [loginip.go L70](file://internal/app/loginip.go#L70)、`SameIPSegment` [loginip.go L87](file://internal/app/loginip.go#L87)、`maskSuffix` [loginip.go L121](file://internal/app/loginip.go#L121) |
| [loginip_test.go](file://internal/app/loginip_test.go)（测试） | go · 144 | `TestRecordLoginIPRollsPrevious` [loginip_test.go L16](file://internal/app/loginip_test.go#L16)、`TestSameIPSegment` [loginip_test.go L78](file://internal/app/loginip_test.go#L78)、`TestLogRequestPersistsIPColumns` [loginip_test.go L102](file://internal/app/loginip_test.go#L102) |
| [loginlogs.go](file://internal/app/loginlogs.go) | go · 39 | `RecordLoginLog` [loginlogs.go L19](file://internal/app/loginlogs.go#L19) |
| [loginlogs_test.go](file://internal/app/loginlogs_test.go)（测试） | go · 34 | `TestRecordLoginLogPersistsIPColumns` [loginlogs_test.go L8](file://internal/app/loginlogs_test.go#L8) |
| [logretention.go](file://internal/app/logretention.go) | go · 155 | `MinRetainDays` [logretention.go L35](file://internal/app/logretention.go#L35)、`MaxRetainDays` [logretention.go L38](file://internal/app/logretention.go#L38)、`LogRetainDays` [logretention.go L41](file://internal/app/logretention.go#L41)、`BalanceLogRetainDays` [logretention.go L46](file://internal/app/logretention.go#L46) |
| [maxoutput_clamp.go](file://internal/app/maxoutput_clamp.go) | go · 155 | `MaxOutputLimit` [maxoutput_clamp.go L62](file://internal/app/maxoutput_clamp.go#L62)、`ClampMaxOutput` [maxoutput_clamp.go L118](file://internal/app/maxoutput_clamp.go#L118) |
| [maxoutput_probe.go](file://internal/app/maxoutput_probe.go) | go · 185 | `maxOutputProbeKey` [maxoutput_probe.go L25](file://internal/app/maxoutput_probe.go#L25)、`ScheduleMaxOutputProbe` [maxoutput_probe.go L31](file://internal/app/maxoutput_probe.go#L31)、`probeMaxOutputOnce` [maxoutput_probe.go L98](file://internal/app/maxoutput_probe.go#L98)、`maxOutputFromCapsCache` [maxoutput_probe.go L120](file://internal/app/maxoutput_probe.go#L120) |
| [migrate.go](file://internal/app/migrate.go) | go · 388 | `migrationMark` [migrate.go L22](file://internal/app/migrate.go#L22)、`RunMigrations` [migrate.go L184](file://internal/app/migrate.go#L184) |


**章节来源** [logging_rowvals.go L1](file://internal/app/logging_rowvals.go#L1)、[logging_rowwrite.go L1](file://internal/app/logging_rowwrite.go#L1)、[logging_util.go L1](file://internal/app/logging_util.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["logRowVals · logging_rowvals.go L31"]
 N2["truncateUTF8 · logging_util.go L36"]
 N1 -->|L51| N2
 N3["insertLogRow · logging_rowwrite.go L33"]
 N4["logInsertSQL · logging_rowwrite.go L10"]
 N3 -->|L34| N4
 N5["updateLogRow · logging_rowwrite.go L41"]
 N6["logUpdateSQL · logging_rowwrite.go L24"]
 N5 -->|L43| N6
 N7["RecordLoginIP · loginip.go L36"]
 N8["IPNormalize · clientip.go L36"]
 N7 -->|L40| N8
 N9["LoginIPChanged · loginip.go L70"]
 N10["strOf · tiers.go L153"]
 N9 -->|L71| N10
 N11["SameIPSegment · loginip.go L87"]
 N12["maskSuffix · loginip.go L121"]
 N11 -->|L111| N12
 N13["Itoa · numberutil.go L88"]
 N12 -->|L122| N13
 N14["RecordLoginLog · loginlogs.go L19"]
 N15["Exec · mydb.go L136"]
 N14 -->|L30| N15
```

**图表来源** [logging_rowvals.go L51](file://internal/app/logging_rowvals.go#L51)、[logging_rowwrite.go L34](file://internal/app/logging_rowwrite.go#L34)、[logging_rowwrite.go L43](file://internal/app/logging_rowwrite.go#L43)、[loginip.go L40](file://internal/app/loginip.go#L40)、[loginip.go L71](file://internal/app/loginip.go#L71)、[loginip.go L111](file://internal/app/loginip.go#L111)、[loginip.go L122](file://internal/app/loginip.go#L122)、[loginlogs.go L30](file://internal/app/loginlogs.go#L30)


**章节来源** [logging_rowvals.go L51](file://internal/app/logging_rowvals.go#L51)、[logging_rowwrite.go L34](file://internal/app/logging_rowwrite.go#L34)、[loginip.go L40](file://internal/app/loginip.go#L40)

## 详细分析

从本组文件可追踪到 24 个其他分组，另有 50 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `ClampMaxOutput` 到 `Itoa`

1. `ClampMaxOutput` [maxoutput_clamp.go L118](file://internal/app/maxoutput_clamp.go#L118)。接收者 `*App`。签名 `func(body map[string]any, src map[string]any, model string) (int, string)`。调用见 `limit, from := a.MaxOutputLimit(src, model)`。局部判断 `body == nil` [maxoutput_clamp.go L119](file://internal/app/maxoutput_clamp.go#L119)，成立时执行 `return 0, ""` [maxoutput_clamp.go L120](file://internal/app/maxoutput_clamp.go#L120)。
2. `MaxOutputLimit` [maxoutput_clamp.go L62](file://internal/app/maxoutput_clamp.go#L62)。接收者 `*App`。签名 `func(src map[string]any, model string) (int, string)`。调用见 `a.ScheduleMaxOutputProbe(sid, model)`。局部判断 `src == nil` [maxoutput_clamp.go L63](file://internal/app/maxoutput_clamp.go#L63)，成立时执行 `return 0, ""` [maxoutput_clamp.go L64](file://internal/app/maxoutput_clamp.go#L64)。
3. `ScheduleMaxOutputProbe` [maxoutput_probe.go L31](file://internal/app/maxoutput_probe.go#L31)。接收者 `*App`。签名 `func(sourceID int, model string)`。调用见 `key := maxOutputProbeKey(sourceID, model)`。局部判断 `sourceID <= 0 || model == ""` [maxoutput_probe.go L32](file://internal/app/maxoutput_probe.go#L32)，成立时执行 `return` [maxoutput_probe.go L33](file://internal/app/maxoutput_probe.go#L33)。
4. `maxOutputProbeKey` [maxoutput_probe.go L25](file://internal/app/maxoutput_probe.go#L25)。签名 `func(sourceID int, model string) string`。调用见 `Itoa(sourceID)`。
5. `Itoa` [numberutil.go L88](file://internal/app/numberutil.go#L88)。目标定义位于本组之外。
- **变更影响** 若调整 `Itoa`，还需检查 `maskSuffix` 在 [loginip.go L122](file://internal/app/loginip.go#L122) 的调用。

```mermaid
flowchart TD
 F0["ClampMaxOutput · maxoutput_clamp.go L118"]
 F0 -->|调用 L122| F1["MaxOutputLimit · maxoutput_clamp.go L62"]
 F1 -->|调用 L98| F2["ScheduleMaxOutputProbe · maxoutput_probe.go L31"]
 F2 -->|调用 L44| F3["maxOutputProbeKey · maxoutput_probe.go L25"]
 F3 -->|调用 L26| F4["Itoa · numberutil.go L88"]
```

**图表来源** [maxoutput_clamp.go L122](file://internal/app/maxoutput_clamp.go#L122)、[maxoutput_clamp.go L98](file://internal/app/maxoutput_clamp.go#L98)、[maxoutput_probe.go L44](file://internal/app/maxoutput_probe.go#L44)、[maxoutput_probe.go L26](file://internal/app/maxoutput_probe.go#L26)

- E1 · `logRowVals` 在 [logging_rowvals.go L51](file://internal/app/logging_rowvals.go#L51) 调用 `truncateUTF8`，目标定义见 [logging_util.go L36](file://internal/app/logging_util.go#L36)。
- E2 · `insertLogRow` 在 [logging_rowwrite.go L34](file://internal/app/logging_rowwrite.go#L34) 调用 `logInsertSQL`，目标定义见 [logging_rowwrite.go L10](file://internal/app/logging_rowwrite.go#L10)。
- E3 · `updateLogRow` 在 [logging_rowwrite.go L43](file://internal/app/logging_rowwrite.go#L43) 调用 `logUpdateSQL`，目标定义见 [logging_rowwrite.go L24](file://internal/app/logging_rowwrite.go#L24)。
- E4 · `RecordLoginIP` 在 [loginip.go L40](file://internal/app/loginip.go#L40) 调用 `IPNormalize`，目标定义见 [clientip.go L36](file://internal/app/clientip.go#L36)。
- E5 · `LoginIPChanged` 在 [loginip.go L71](file://internal/app/loginip.go#L71) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E6 · `SameIPSegment` 在 [loginip.go L111](file://internal/app/loginip.go#L111) 调用 `maskSuffix`，目标定义见 [loginip.go L121](file://internal/app/loginip.go#L121)。
- E7 · `maskSuffix` 在 [loginip.go L122](file://internal/app/loginip.go#L122) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E8 · `RecordLoginLog` 在 [loginlogs.go L30](file://internal/app/loginlogs.go#L30) 调用 `Exec`，目标定义见 [mydb.go L136](file://internal/mydb/mydb.go#L136)。
- E9 · `LogRetainDays` 在 [logretention.go L42](file://internal/app/logretention.go#L42) 调用 `clampRetainDays`，目标定义见 [logretention.go L52](file://internal/app/logretention.go#L52)。
- E10 · `BalanceLogRetainDays` 在 [logretention.go L47](file://internal/app/logretention.go#L47) 调用 `SettingInt`，目标定义见 [settings.go L60](file://internal/app/settings.go#L60)。
- E11 · `PurgeExpiredRequestLogs` 在 [logretention.go L67](file://internal/app/logretention.go#L67) 调用 `LogRetainDays`，目标定义见 [logretention.go L41](file://internal/app/logretention.go#L41)。
- E12 · `PurgeExpiredBalanceLogs` 在 [logretention.go L106](file://internal/app/logretention.go#L106) 调用 `BalanceLogRetainDays`，目标定义见 [logretention.go L46](file://internal/app/logretention.go#L46)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `minFloat` 在 [logging_util.go L15](file://internal/app/logging_util.go#L15) 判断 `a < b`。该分支执行 `return a`，见 [logging_util.go L16](file://internal/app/logging_util.go#L16)。
- `RecordLoginIP` 在 [loginip.go L37](file://internal/app/loginip.go#L37) 判断 `userID <= 0`。该分支执行 `return`，见 [loginip.go L38](file://internal/app/loginip.go#L38)。
- `RecordLoginLog` 在 [loginlogs.go L20](file://internal/app/loginlogs.go#L20) 判断 `a == nil || a.DB == nil`。该分支执行 `return`，见 [loginlogs.go L21](file://internal/app/loginlogs.go#L21)。
- `clampRetainDays` 在 [logretention.go L53](file://internal/app/logretention.go#L53) 判断 `n < minRetainDays || n > maxRetainDays`。该分支执行 `return DefaultLogRetainDays`，见 [logretention.go L54](file://internal/app/logretention.go#L54)。
- `MaxOutputLimit` 在 [maxoutput_clamp.go L63](file://internal/app/maxoutput_clamp.go#L63) 判断 `src == nil`。该分支执行 `return 0, ""`，见 [maxoutput_clamp.go L64](file://internal/app/maxoutput_clamp.go#L64)。
- `ScheduleMaxOutputProbe` 在 [maxoutput_probe.go L32](file://internal/app/maxoutput_probe.go#L32) 判断 `sourceID <= 0 || model == ""`。该分支执行 `return`，见 [maxoutput_probe.go L33](file://internal/app/maxoutput_probe.go#L33)。
- `maxFloat` 在 [logging_util.go L22](file://internal/app/logging_util.go#L22) 判断 `a > b`。该分支执行 `return a`，见 [logging_util.go L23](file://internal/app/logging_util.go#L23)。
- `LoginIPChanged` 在 [loginip.go L73](file://internal/app/loginip.go#L73) 判断 `last == "" || prev == ""`。该分支执行 `return false`，见 [loginip.go L74](file://internal/app/loginip.go#L74)。
- `PurgeExpiredRequestLogs` 在 [logretention.go L64](file://internal/app/logretention.go#L64) 判断 `a.DB == nil`。该分支执行 `return 0`，见 [logretention.go L65](file://internal/app/logretention.go#L65)。
- `MaxOutputLimit` 在 [maxoutput_clamp.go L67](file://internal/app/maxoutput_clamp.go#L67) 判断 `sid <= 0`。该分支执行 `return 0, ""`，见 [maxoutput_clamp.go L68](file://internal/app/maxoutput_clamp.go#L68)。
- `ScheduleMaxOutputProbe` 在 [maxoutput_probe.go L35](file://internal/app/maxoutput_probe.go#L35) 判断 `!a.AutoProbeEnabled()`。该分支执行 `return`，见 [maxoutput_probe.go L36](file://internal/app/maxoutput_probe.go#L36)。
- `absFloat` 在 [logging_util.go L29](file://internal/app/logging_util.go#L29) 判断 `v < 0`。该分支执行 `return -v`，见 [logging_util.go L30](file://internal/app/logging_util.go#L30)。


**章节来源** [maxoutput_clamp.go L118](file://internal/app/maxoutput_clamp.go#L118)、[maxoutput_probe.go L31](file://internal/app/maxoutput_probe.go#L31)、[numberutil.go L88](file://internal/app/numberutil.go#L88)

## 依赖分析

实际读到 10 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `encoding/json` — [maxoutput_probe.go](file://internal/app/maxoutput_probe.go)
- `fmt` — [loginip_test.go](file://internal/app/loginip_test.go)
- `hash/fnv` — [migrate.go](file://internal/app/migrate.go)
- `log` — [loginip.go](file://internal/app/loginip.go)
- `net` — [loginip.go](file://internal/app/loginip.go)
- `strconv` — [migrate.go](file://internal/app/migrate.go)
- `strings` — [logging_pending_test.go](file://internal/app/logging_pending_test.go)
- `sync` — [maxoutput_probe.go](file://internal/app/maxoutput_probe.go)
- `testing` — [logging_pending_test.go](file://internal/app/logging_pending_test.go)
- `time` — [logging_pending_test.go](file://internal/app/logging_pending_test.go)

### 来自其他分组的调用

- I1 · `main` 在 [main.go L79](file://cmd/aiapigo/main.go#L79) 调用 `RunMigrations`，目标定义见 [migrate.go L184](file://internal/app/migrate.go#L184)。
- I2 · `runMaintenance` 在 [maintenance.go L153](file://cmd/aiapigo/maintenance.go#L153) 调用 `RunMigrations`，目标定义见 [migrate.go L184](file://internal/app/migrate.go#L184)。
- I3 · `BuildAttemptRequest` 在 [attempt_build.go L60](file://internal/app/attempt_build.go#L60) 调用 `ClampMaxOutput`，目标定义见 [maxoutput_clamp.go L118](file://internal/app/maxoutput_clamp.go#L118)。
- I4 · `AuditBackfillFromBalanceLogs` 在 [auditbackfill.go L71](file://internal/app/auditbackfill.go#L71) 调用 `maxFloat`，目标定义见 [logging_util.go L21](file://internal/app/logging_util.go#L21)。
- I5 · `AuditBackfillFromBalanceLogs` 在 [auditbackfill.go L72](file://internal/app/auditbackfill.go#L72) 调用 `maxFloat`，目标定义见 [logging_util.go L21](file://internal/app/logging_util.go#L21)。
- I6 · `writePurchaseLogInTx` 在 [balancepurchase_debit.go L78](file://internal/app/balancepurchase_debit.go#L78) 调用 `truncateUTF8`，目标定义见 [logging_util.go L36](file://internal/app/logging_util.go#L36)。


**章节来源** [maxoutput_probe.go](file://internal/app/maxoutput_probe.go)、[loginip_test.go](file://internal/app/loginip_test.go)、[migrate.go](file://internal/app/migrate.go)

## 性能考虑

在本范围发出的调用边中，`strOf` 被指向 16 次，定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L153](file://internal/app/tiers.go#L153)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [logging_pending_test.go](file://internal/app/logging_pending_test.go)、[logging_rowvals.go](file://internal/app/logging_rowvals.go)、[logging_rowwrite.go](file://internal/app/logging_rowwrite.go)
