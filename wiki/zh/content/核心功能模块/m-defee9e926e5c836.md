# `internal/app · 18`

<cite>
**本文引用的文件**

- [kiro_messages.go](file://internal/app/kiro_messages.go)
- [kiro_upstream.go](file://internal/app/kiro_upstream.go)
- [levels.go](file://internal/app/levels.go)
- [limit.go](file://internal/app/limit.go)
- [logging.go](file://internal/app/logging.go)
- [logging_cost.go](file://internal/app/logging_cost.go)
- [logging_payload.go](file://internal/app/logging_payload.go)
- [logging_pending.go](file://internal/app/logging_pending.go)
- [logging_pending_sweep.go](file://internal/app/logging_pending_sweep.go)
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

`internal/app · 18` 覆盖 12 个文件，共 1789 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 12 个。图谱记录了 56 个符号定义和 207 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [kiro_messages.go](file://internal/app/kiro_messages.go)、[kiro_upstream.go](file://internal/app/kiro_upstream.go)、[kiro_uuid_test.go](file://internal/app/kiro_uuid_test.go)

## 核心组件

### 文件自述（首行摘录）

- [logging.go L1](file://internal/app/logging.go#L1) · `请求日志与计费扣款。`
- [logging_cost.go L1](file://internal/app/logging_cost.go#L1) · `request_logs.cost 的回写（2026-12-05 新增）。`
- [logging_pending.go L1](file://internal/app/logging_pending.go#L1) · `请求日志「先占位、后回填」：入口落一行 status=2，结束 UPDATE 同一行。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [kiro_messages.go](file://internal/app/kiro_messages.go) | go · 173 | `KiroText` [kiro_messages.go L17](file://internal/app/kiro_messages.go#L17)、`KiroTools` [kiro_messages.go L43](file://internal/app/kiro_messages.go#L43)、`KiroSplitMessages` [kiro_messages.go L101](file://internal/app/kiro_messages.go#L101) |
| [kiro_upstream.go](file://internal/app/kiro_upstream.go) | go · 358 | `KiroParseCredential` [kiro_upstream.go L43](file://internal/app/kiro_upstream.go#L43)、`KiroSerializeCredential` [kiro_upstream.go L76](file://internal/app/kiro_upstream.go#L76)、`KiroNeedsRefresh` [kiro_upstream.go L91](file://internal/app/kiro_upstream.go#L91)、`kiroRegionValid` [kiro_upstream.go L99](file://internal/app/kiro_upstream.go#L99) |
| [kiro_uuid_test.go](file://internal/app/kiro_uuid_test.go)（测试） | go · 54 | `TestFormatUUIDShape` [kiro_uuid_test.go L16](file://internal/app/kiro_uuid_test.go#L16)、`TestKiroUUID4IsRFC4122v4` [kiro_uuid_test.go L33](file://internal/app/kiro_uuid_test.go#L33)、`TestFormatUUIDShortInput` [kiro_uuid_test.go L50](file://internal/app/kiro_uuid_test.go#L50) |
| [levels.go](file://internal/app/levels.go) | go · 178 | `osWriteFile` [levels.go L11](file://internal/app/levels.go#L11)、`osRemove` [levels.go L13](file://internal/app/levels.go#L13)、`LevelName` [levels.go L30](file://internal/app/levels.go#L30)、`UserAllowedTierMask` [levels.go L80](file://internal/app/levels.go#L80) |
| [limit.go](file://internal/app/limit.go) | go · 85 | `ClientUsedToday` [limit.go L15](file://internal/app/limit.go#L15)、`RateHit` [limit.go L53](file://internal/app/limit.go#L53)、`PurgeOldRateCounters` [limit.go L75](file://internal/app/limit.go#L75) |
| [logging.go](file://internal/app/logging.go) | go · 454 | `dbErrSource` [logging.go L81](file://internal/app/logging.go#L81)、`LogRequest` [logging.go L94](file://internal/app/logging.go#L94)、`BillingCharge` [logging.go L198](file://internal/app/logging.go#L198)、`billingApply` [logging.go L328](file://internal/app/logging.go#L328) |
| [logging_cost.go](file://internal/app/logging_cost.go) | go · 44 | `writeRequestLogCost` [logging_cost.go L36](file://internal/app/logging_cost.go#L36) |
| [logging_insertid_test.go](file://internal/app/logging_insertid_test.go)（测试） | go · 98 | `TestLogRequestReturnsInsertID` [logging_insertid_test.go L31](file://internal/app/logging_insertid_test.go#L31)、`TestWriteRequestLogCostHitsOwnRow` [logging_insertid_test.go L73](file://internal/app/logging_insertid_test.go#L73) |
| [logging_payload.go](file://internal/app/logging_payload.go) | go · 97 | `resolvePayload` [logging_payload.go L31](file://internal/app/logging_payload.go#L31) |
| [logging_pending.go](file://internal/app/logging_pending.go) | go · 133 | `logPendingWriteErr` [logging_pending.go L15](file://internal/app/logging_pending.go#L15)、`BeginPendingLog` [logging_pending.go L33](file://internal/app/logging_pending.go#L33)、`WithPendingLogID` [logging_pending.go L71](file://internal/app/logging_pending.go#L71)、`PendingLogIDFrom` [logging_pending.go L79](file://internal/app/logging_pending.go#L79) |
| [logging_pending_e2e_test.go](file://internal/app/logging_pending_e2e_test.go)（测试） | go · 79 | `TestPendingLogFilledInPlace` [logging_pending_e2e_test.go L17](file://internal/app/logging_pending_e2e_test.go#L17) |
| [logging_pending_sweep.go](file://internal/app/logging_pending_sweep.go) | go · 36 | `SweepStalePendingLogs` [logging_pending_sweep.go L19](file://internal/app/logging_pending_sweep.go#L19) |


**章节来源** [logging.go L1](file://internal/app/logging.go#L1)、[logging_cost.go L1](file://internal/app/logging_cost.go#L1)、[logging_pending.go L1](file://internal/app/logging_pending.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["KiroText · kiro_messages.go L17"]
 N2["strOf · tiers.go L153"]
 N1 -->|L31| N2
 N3["KiroSplitMessages · kiro_messages.go L101"]
 N3 -->|L114| N1
 N4["KiroParseCredential · kiro_upstream.go L43"]
 N5["firstNonEmpty · kiro_upstream.go L243"]
 N4 -->|L52| N5
 N6["KiroNeedsRefresh · kiro_upstream.go L91"]
 N7["nowMs · trae.go L733"]
 N6 -->|L95| N7
 N8["KiroOIDCURL · kiro_upstream.go L107"]
 N9["kiroRegionValid · kiro_upstream.go L99"]
 N8 -->|L108| N9
 N10["KiroMachineID · kiro_upstream.go L115"]
 N11["sha1Sum · kiro_upstream.go L267"]
 N10 -->|L116| N11
 N12["KiroUserAgent · kiro_upstream.go L121"]
 N12 -->|L122| N10
 N13["KiroUUID4 · kiro_upstream.go L128"]
 N14["formatUUID · kiro_upstream.go L254"]
 N13 -->|L133| N14
```

**图表来源** [kiro_messages.go L31](file://internal/app/kiro_messages.go#L31)、[kiro_messages.go L114](file://internal/app/kiro_messages.go#L114)、[kiro_upstream.go L52](file://internal/app/kiro_upstream.go#L52)、[kiro_upstream.go L95](file://internal/app/kiro_upstream.go#L95)、[kiro_upstream.go L108](file://internal/app/kiro_upstream.go#L108)、[kiro_upstream.go L116](file://internal/app/kiro_upstream.go#L116)、[kiro_upstream.go L122](file://internal/app/kiro_upstream.go#L122)、[kiro_upstream.go L133](file://internal/app/kiro_upstream.go#L133)


**章节来源** [kiro_messages.go L31](file://internal/app/kiro_messages.go#L31)、[kiro_upstream.go L52](file://internal/app/kiro_upstream.go#L52)

## 详细分析

从本组文件可追踪到 20 个其他分组，另有 136 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `KiroBuildRequest` 到 `sha1Sum`

1. `KiroBuildRequest` [kiro_upstream.go L170](file://internal/app/kiro_upstream.go#L170)。接收者 `*App`。签名 `func(src map[string]any, cred *KiroCred, body map[string]any, stream bool) (*UpstreamRequest, error)`。调用见 `headers := KiroUpstreamHeaders(cred)`。局部判断 `cred.AccessToken == ""` [kiro_upstream.go L171](file://internal/app/kiro_upstream.go#L171)，成立时返回 [kiro_upstream.go L172](file://internal/app/kiro_upstream.go#L172)。
2. `KiroUpstreamHeaders` [kiro_upstream.go L219](file://internal/app/kiro_upstream.go#L219)。签名 `func(c *KiroCred) []HeaderKV`。调用见 `KiroUserAgent(c)`。
3. `KiroUserAgent` [kiro_upstream.go L121](file://internal/app/kiro_upstream.go#L121)。签名 `func(c *KiroCred) string`。调用见 `mid := KiroMachineID(c)`。
4. `KiroMachineID` [kiro_upstream.go L115](file://internal/app/kiro_upstream.go#L115)。签名 `func(c *KiroCred) string`。调用 `sha1Sum`。末尾为 `return sum[:32]` [kiro_upstream.go L117](file://internal/app/kiro_upstream.go#L117)。
5. `sha1Sum` [kiro_upstream.go L267](file://internal/app/kiro_upstream.go#L267)。签名 `func(s string) string`。末尾为 `return hex.EncodeToString(sum[:])` [kiro_upstream.go L269](file://internal/app/kiro_upstream.go#L269)。

```mermaid
flowchart TD
 F0["KiroBuildRequest · kiro_upstream.go L170"]
 F0 -->|调用 L208| F1["KiroUpstreamHeaders · kiro_upstream.go L219"]
 F1 -->|调用 L230| F2["KiroUserAgent · kiro_upstream.go L121"]
 F2 -->|调用 L122| F3["KiroMachineID · kiro_upstream.go L115"]
 F3 -->|调用 L116| F4["sha1Sum · kiro_upstream.go L267"]
```

**图表来源** [kiro_upstream.go L208](file://internal/app/kiro_upstream.go#L208)、[kiro_upstream.go L230](file://internal/app/kiro_upstream.go#L230)、[kiro_upstream.go L122](file://internal/app/kiro_upstream.go#L122)、[kiro_upstream.go L116](file://internal/app/kiro_upstream.go#L116)

- E1 · `KiroText` 在 [kiro_messages.go L31](file://internal/app/kiro_messages.go#L31) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E2 · `KiroSplitMessages` 在 [kiro_messages.go L114](file://internal/app/kiro_messages.go#L114) 调用 `KiroText`，目标定义见 [kiro_messages.go L17](file://internal/app/kiro_messages.go#L17)。
- E3 · `KiroParseCredential` 在 [kiro_upstream.go L52](file://internal/app/kiro_upstream.go#L52) 调用 `firstNonEmpty`，目标定义见 [kiro_upstream.go L243](file://internal/app/kiro_upstream.go#L243)。
- E4 · `KiroNeedsRefresh` 在 [kiro_upstream.go L95](file://internal/app/kiro_upstream.go#L95) 调用 `nowMs`，目标定义见 [trae.go L733](file://internal/app/trae.go#L733)。
- E5 · `KiroOIDCURL` 在 [kiro_upstream.go L108](file://internal/app/kiro_upstream.go#L108) 调用 `kiroRegionValid`，目标定义见 [kiro_upstream.go L99](file://internal/app/kiro_upstream.go#L99)。
- E6 · `KiroMachineID` 在 [kiro_upstream.go L116](file://internal/app/kiro_upstream.go#L116) 调用 `sha1Sum`，目标定义见 [kiro_upstream.go L267](file://internal/app/kiro_upstream.go#L267)。
- E7 · `KiroUserAgent` 在 [kiro_upstream.go L122](file://internal/app/kiro_upstream.go#L122) 调用 `KiroMachineID`，目标定义见 [kiro_upstream.go L115](file://internal/app/kiro_upstream.go#L115)。
- E8 · `KiroUUID4` 在 [kiro_upstream.go L133](file://internal/app/kiro_upstream.go#L133) 调用 `formatUUID`，目标定义见 [kiro_upstream.go L254](file://internal/app/kiro_upstream.go#L254)。
- E9 · `KiroBuildRequest` 在 [kiro_upstream.go L178](file://internal/app/kiro_upstream.go#L178) 调用 `KiroMapModel`，目标定义见 [kiro_upstream.go L137](file://internal/app/kiro_upstream.go#L137)。
- E10 · `KiroUpstreamHeaders` 在 [kiro_upstream.go L228](file://internal/app/kiro_upstream.go#L228) 调用 `KiroUUID4`，目标定义见 [kiro_upstream.go L128](file://internal/app/kiro_upstream.go#L128)。
- E11 · `KiroRefreshToken` 在 [kiro_upstream.go L293](file://internal/app/kiro_upstream.go#L293) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E12 · `RoundTo` 在 [levels.go L92](file://internal/app/levels.go#L92) 调用 `roundTo`，目标定义见 [numberutil.go L163](file://internal/app/numberutil.go#L163)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `KiroText` 在 [kiro_messages.go L22](file://internal/app/kiro_messages.go#L22) 判断 `!ok`。该分支执行 `return ""`，见 [kiro_messages.go L23](file://internal/app/kiro_messages.go#L23)。
- `KiroParseCredential` 在 [kiro_upstream.go L49](file://internal/app/kiro_upstream.go#L49) 判断 `json.Unmarshal([]byte(plain), &j) != nil`。该分支执行 `return nil`，见 [kiro_upstream.go L50](file://internal/app/kiro_upstream.go#L50)。
- `UserAllowedTierMask` 在 [levels.go L81](file://internal/app/levels.go#L81) 判断 `tierLevel >= TierMax`。该分支执行 `return 15`，见 [levels.go L82](file://internal/app/levels.go#L82)。
- `PurgeOldRateCounters` 在 [limit.go L81](file://internal/app/limit.go#L81) 判断 `err != nil`。该分支执行 `return 0`，见 [limit.go L82](file://internal/app/limit.go#L82)。
- `dbErrSource` 在 [logging.go L82](file://internal/app/logging.go#L82) 判断 `s == ""`。该分支执行 `return nil`，见 [logging.go L83](file://internal/app/logging.go#L83)。
- `writeRequestLogCost` 在 [logging_cost.go L37](file://internal/app/logging_cost.go#L37) 判断 `a == nil || a.DB == nil || logID <= 0 || cost <= 0`。该分支执行 `return`，见 [logging_cost.go L38](file://internal/app/logging_cost.go#L38)。
- `BeginPendingLog` 在 [logging_pending.go L34](file://internal/app/logging_pending.go#L34) 判断 `a == nil || a.DB == nil`。该分支执行 `return 0`，见 [logging_pending.go L35](file://internal/app/logging_pending.go#L35)。
- `SweepStalePendingLogs` 在 [logging_pending_sweep.go L20](file://internal/app/logging_pending_sweep.go#L20) 判断 `a == nil || a.DB == nil`。该分支执行 `return 0`，见 [logging_pending_sweep.go L21](file://internal/app/logging_pending_sweep.go#L21)。
- `KiroTools` 在 [kiro_messages.go L80](file://internal/app/kiro_messages.go#L80) 判断 `len(out) > 0`。该分支执行 `return out`，见 [kiro_messages.go L81](file://internal/app/kiro_messages.go#L81)。
- `KiroParseCredential` 在 [kiro_upstream.go L53](file://internal/app/kiro_upstream.go#L53) 判断 `access == "" || len(access) > 8192`。该分支执行 `return nil`，见 [kiro_upstream.go L54](file://internal/app/kiro_upstream.go#L54)。
- `UserAllowedTierMask` 在 [levels.go L84](file://internal/app/levels.go#L84) 判断 `tierLevel <= 0`。该分支执行 `return 1`，见 [levels.go L85](file://internal/app/levels.go#L85)。
- `BillingCharge` 在 [logging.go L200](file://internal/app/logging.go#L200) 判断 `userID <= 0`。该分支执行 `return 0`，见 [logging.go L201](file://internal/app/logging.go#L201)。


**章节来源** [kiro_upstream.go L170](file://internal/app/kiro_upstream.go#L170)、[kiro_messages.go L31](file://internal/app/kiro_messages.go#L31)、[tiers.go L153](file://internal/app/tiers.go#L153)

## 依赖分析

实际读到 14 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `context` — [logging_pending.go](file://internal/app/logging_pending.go)
- `crypto/rand` — [kiro_upstream.go](file://internal/app/kiro_upstream.go)
- `crypto/sha1` — [kiro_messages.go](file://internal/app/kiro_messages.go)
- `encoding/binary` — [kiro_upstream.go](file://internal/app/kiro_upstream.go)
- `encoding/hex` — [kiro_messages.go](file://internal/app/kiro_messages.go)
- `encoding/json` — [kiro_upstream.go](file://internal/app/kiro_upstream.go)
- `errors` — [logging.go](file://internal/app/logging.go)
- `fmt` — [kiro_upstream.go](file://internal/app/kiro_upstream.go)
- `log` — [logging.go](file://internal/app/logging.go)
- `os` — [levels.go](file://internal/app/levels.go)
- `regexp` — [kiro_upstream.go](file://internal/app/kiro_upstream.go)
- `strings` — [kiro_messages.go](file://internal/app/kiro_messages.go)

### 来自其他分组的调用

- I1 · `intOf` 在 [main.go L106](file://cmd/backfillsession/main.go#L106) 调用 `AtoiSafe`，目标定义见 [levels.go L130](file://internal/app/levels.go#L130)。
- I2 · `intOf` 在 [main.go L108](file://cmd/backfillsession/main.go#L108) 调用 `AtoiSafe`，目标定义见 [levels.go L130](file://internal/app/levels.go#L130)。
- I3 · `buildClient` 在 [auth.go L205](file://internal/app/auth.go#L205) 调用 `UserAllowedTierMask`，目标定义见 [levels.go L80](file://internal/app/levels.go#L80)。
- I4 · `settleUncoveredTokens` 在 [billing_uncovered.go L77](file://internal/app/billing_uncovered.go#L77) 调用 `billingApply`，目标定义见 [logging.go L328](file://internal/app/logging.go#L328)。
- I5 · `CredentialError` 在 [credential_check.go L52](file://internal/app/credential_check.go#L52) 调用 `KiroParseCredential`，目标定义见 [kiro_upstream.go L43](file://internal/app/kiro_upstream.go#L43)。
- I6 · `ProxyWithFailover` 在 [failover.go L250](file://internal/app/failover.go#L250) 调用 `PendingLogIDFrom`，目标定义见 [logging_pending.go L79](file://internal/app/logging_pending.go#L79)。


**章节来源** [logging_pending.go](file://internal/app/logging_pending.go)、[kiro_upstream.go](file://internal/app/kiro_upstream.go)、[kiro_messages.go](file://internal/app/kiro_messages.go)

## 性能考虑

在本范围发出的调用边中，`intOf` 被指向 17 次，定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L132](file://internal/app/tiers.go#L132)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [kiro_messages.go](file://internal/app/kiro_messages.go)、[kiro_upstream.go](file://internal/app/kiro_upstream.go)、[kiro_uuid_test.go](file://internal/app/kiro_uuid_test.go)
