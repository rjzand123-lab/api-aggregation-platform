# `internal/app · 64`

<cite>
**本文引用的文件**

- [upstream_code.go](file://internal/app/upstream_code.go)
- [upstream_code_norm.go](file://internal/app/upstream_code_norm.go)
- [upstream_fields.go](file://internal/app/upstream_fields.go)
- [upstream_queue.go](file://internal/app/upstream_queue.go)
- [urlguard.go](file://internal/app/urlguard.go)
- [usagedaily.go](file://internal/app/usagedaily.go)
- [userauth_mail.go](file://internal/app/userauth_mail.go)
- [userauth_remote.go](file://internal/app/userauth_remote.go)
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

`internal/app · 64` 覆盖 12 个文件，共 2132 行，其中按路径识别的测试文件有 4 个。文件类型分布为 go 12 个。图谱记录了 80 个符号定义和 143 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [upstream_code.go](file://internal/app/upstream_code.go)、[upstream_code_norm.go](file://internal/app/upstream_code_norm.go)、[upstream_fields.go](file://internal/app/upstream_fields.go)

## 核心组件

### 文件自述（首行摘录）

- [upstream_code.go L1](file://internal/app/upstream_code.go#L1) · `上游业务错误码的提取与归一（客户端可见错误码的来源）。`
- [upstream_code_norm.go L1](file://internal/app/upstream_code_norm.go#L1) · `上游业务码的归一规则（取码见 upstream_code.go）：精确码表 → 子串规则。`
- [upstream_fields.go L1](file://internal/app/upstream_fields.go#L1) · `上游能力自适应：剥离非标准字段`
- [urlguard.go L1](file://internal/app/urlguard.go#L1) · `出站 URL 安全守卫（SSRF 防护）。`
- [usagedaily.go L1](file://internal/app/usagedaily.go#L1) · `日用量汇总：把每次请求的用量先累加到 Redis 的「分钟桶」，再由调度器`
- [userauth_mail.go L1](file://internal/app/userauth_mail.go#L1) · `本地用户系统的验证码邮件发送（走邮箱网关 API）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [upstream_code.go](file://internal/app/upstream_code.go) | go · 204 | `UpstreamCodeOf` [upstream_code.go L72](file://internal/app/upstream_code.go#L72)、`isGatewayStatusCode` [upstream_code.go L108](file://internal/app/upstream_code.go#L108)、`codeInObject` [upstream_code.go L116](file://internal/app/upstream_code.go#L116)、`upstreamCodeFromText` [upstream_code.go L149](file://internal/app/upstream_code.go#L149) |
| [upstream_code_norm.go](file://internal/app/upstream_code_norm.go) | go · 95 | `NormalizeUpstreamCode` [upstream_code_norm.go L64](file://internal/app/upstream_code_norm.go#L64)、`UpstreamCodePair` [upstream_code_norm.go L89](file://internal/app/upstream_code_norm.go#L89) |
| [upstream_fields.go](file://internal/app/upstream_fields.go) | go · 225 | `isThinkingStripField` [upstream_fields.go L113](file://internal/app/upstream_fields.go#L113)、`StripUnsupportedFields` [upstream_fields.go L124](file://internal/app/upstream_fields.go#L124)、`unsupportedFieldsKey` [upstream_fields.go L142](file://internal/app/upstream_fields.go#L142)、`markUnsupportedFields` [upstream_fields.go L150](file://internal/app/upstream_fields.go#L150) |
| [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)（测试） | go · 145 | `useHeaderTimeoutClient` [upstream_header_timeout_test.go L17](file://internal/app/upstream_header_timeout_test.go#L17)、`TestForwardOnceHeaderTimeout` [upstream_header_timeout_test.go L32](file://internal/app/upstream_header_timeout_test.go#L32)、`TestForwardOnceStreamBodyNotLimitedByHeaderTimeout` [upstream_header_timeout_test.go L69](file://internal/app/upstream_header_timeout_test.go#L69)、`TestForwardOnceNonStreamNotLimitedByHeaderTimeout` [upstream_header_timeout_test.go L107](file://internal/app/upstream_header_timeout_test.go#L107) |
| [upstream_queue.go](file://internal/app/upstream_queue.go) | go · 139 | `unescapeJSONText` [upstream_queue.go L38](file://internal/app/upstream_queue.go#L38)、`UpstreamQueueSignal` [upstream_queue.go L54](file://internal/app/upstream_queue.go#L54)、`firstSeconds` [upstream_queue.go L81](file://internal/app/upstream_queue.go#L81)、`QueueRetrySeconds` [upstream_queue.go L94](file://internal/app/upstream_queue.go#L94) |
| [upstream_queue_test.go](file://internal/app/upstream_queue_test.go)（测试） | go · 90 | `TestUpstreamCodeOfPrefersNestedBusinessCode` [upstream_queue_test.go L13](file://internal/app/upstream_queue_test.go#L13)、`TestUpstreamCodeFromStreamReason` [upstream_queue_test.go L19](file://internal/app/upstream_queue_test.go#L19)、`TestNormalizeQueueCode` [upstream_queue_test.go L27](file://internal/app/upstream_queue_test.go#L27)、`TestUpstreamQueueSignal` [upstream_queue_test.go L33](file://internal/app/upstream_queue_test.go#L33) |
| [upstream_reject_test.go](file://internal/app/upstream_reject_test.go)（测试） | go · 165 | `noSettingsApp` [upstream_reject_test.go L35](file://internal/app/upstream_reject_test.go#L35)、`TestStripFingerprintBreaksGateSpans` [upstream_reject_test.go L37](file://internal/app/upstream_reject_test.go#L37)、`TestStripFingerprintIdempotent` [upstream_reject_test.go L56](file://internal/app/upstream_reject_test.go#L56)、`TestStripFingerprintLeavesOrdinaryTextAlone` [upstream_reject_test.go L64](file://internal/app/upstream_reject_test.go#L64) |
| [urlguard.go](file://internal/app/urlguard.go) | go · 195 | `UrlGuardError` [urlguard.go L27](file://internal/app/urlguard.go#L27)、`urlHostIsPrivate` [urlguard.go L62](file://internal/app/urlguard.go#L62)、`guardedDialContext` [urlguard.go L110](file://internal/app/urlguard.go#L110)、`isPrivateIP` [urlguard.go L135](file://internal/app/urlguard.go#L135) |
| [usagedaily.go](file://internal/app/usagedaily.go) | go · 410 | `UsageDailyAdd` [usagedaily.go L35](file://internal/app/usagedaily.go#L35)、`UsageDailyFlush` [usagedaily.go L92](file://internal/app/usagedaily.go#L92)、`parseUsageBucket` [usagedaily.go L168](file://internal/app/usagedaily.go#L168)、`flushUsageBucket` [usagedaily.go L254](file://internal/app/usagedaily.go#L254) |
| [userauth_bind_test.go](file://internal/app/userauth_bind_test.go)（测试） | go · 102 | `TestRemoteAuthSendBindRequest` [userauth_bind_test.go L12](file://internal/app/userauth_bind_test.go#L12)、`TestRemoteAuthVerifyBindRequest` [userauth_bind_test.go L37](file://internal/app/userauth_bind_test.go#L37)、`TestRemoteAuthBindReturnsPlatformMessage` [userauth_bind_test.go L62](file://internal/app/userauth_bind_test.go#L62)、`TestRemoteAuthBindNetworkFailureIsError` [userauth_bind_test.go L76](file://internal/app/userauth_bind_test.go#L76) |
| [userauth_mail.go](file://internal/app/userauth_mail.go) | go · 77 | `UserAuthMailConfigFromSettings` [userauth_mail.go L23](file://internal/app/userauth_mail.go#L23)、`SendUserAuthMail` [userauth_mail.go L32](file://internal/app/userauth_mail.go#L32)、`UserAuthMailBody` [userauth_mail.go L68](file://internal/app/userauth_mail.go#L68) |
| [userauth_remote.go](file://internal/app/userauth_remote.go) | go · 285 | `RemoteAuthKeyParts` [userauth_remote.go L48](file://internal/app/userauth_remote.go#L48)、`splitRemoteAuthKey` [userauth_remote.go L52](file://internal/app/userauth_remote.go#L52)、`remoteAuthSignature` [userauth_remote.go L63](file://internal/app/userauth_remote.go#L63)、`RemoteAuthLogin` [userauth_remote.go L74](file://internal/app/userauth_remote.go#L74) |


**章节来源** [upstream_code.go L1](file://internal/app/upstream_code.go#L1)、[upstream_code_norm.go L1](file://internal/app/upstream_code_norm.go#L1)、[upstream_fields.go L1](file://internal/app/upstream_fields.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["UpstreamCodeOf · upstream_code.go L72"]
 N2["unescapeJSONText · upstream_queue.go L38"]
 N1 -->|L78| N2
 N3["codeInObject · upstream_code.go L116"]
 N3 -->|L122| N3
 N4["upstreamCodeFromText · upstream_code.go L149"]
 N5["codeScalar · upstream_code.go L180"]
 N4 -->|L161| N5
 N6["trimNumStr · workbuddy_probe.go L578"]
 N5 -->|L186| N6
 N7["UpstreamCodePair · upstream_code_norm.go L89"]
 N7 -->|L90| N1
 N8["StripUnsupportedFields · upstream_fields.go L124"]
 N9["copyMap · auth.go L279"]
 N8 -->|L134| N9
 N10["unsupportedFieldsKey · upstream_fields.go L142"]
 N11["Itoa · numberutil.go L88"]
 N10 -->|L143| N11
 N12["markUnsupportedFields · upstream_fields.go L150"]
 N12 -->|L154| N10
```

**图表来源** [upstream_code.go L78](file://internal/app/upstream_code.go#L78)、[upstream_code.go L122](file://internal/app/upstream_code.go#L122)、[upstream_code.go L161](file://internal/app/upstream_code.go#L161)、[upstream_code.go L186](file://internal/app/upstream_code.go#L186)、[upstream_code_norm.go L90](file://internal/app/upstream_code_norm.go#L90)、[upstream_fields.go L134](file://internal/app/upstream_fields.go#L134)、[upstream_fields.go L143](file://internal/app/upstream_fields.go#L143)、[upstream_fields.go L154](file://internal/app/upstream_fields.go#L154)


**章节来源** [upstream_code.go L78](file://internal/app/upstream_code.go#L78)、[upstream_code_norm.go L90](file://internal/app/upstream_code_norm.go#L90)、[upstream_fields.go L134](file://internal/app/upstream_fields.go#L134)

## 详细分析

从本组文件可追踪到 16 个其他分组，另有 66 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `UsageDailyFlush` 到 `Exec`

1. `UsageDailyFlush` [usagedaily.go L92](file://internal/app/usagedaily.go#L92)。接收者 `*App`。签名 `func() (buckets, rows int)`。遍历 `keys` 时 [usagedaily.go L104](file://internal/app/usagedaily.go#L104)。调用见 `n := a.flushUsageBucket(fields)`。局部判断 `a.Redis == nil` [usagedaily.go L93](file://internal/app/usagedaily.go#L93)，成立时执行 `return 0, 0` [usagedaily.go L94](file://internal/app/usagedaily.go#L94)。
2. `flushUsageBucket` [usagedaily.go L254](file://internal/app/usagedaily.go#L254)。接收者 `*App`。签名 `func(fields map[string]string) int`。调用见 `n, failed := a.writeUsageSrcRows(srcMap)`。局部判断 `failed` [usagedaily.go L262](file://internal/app/usagedaily.go#L262)，成立时执行 `return -1` [usagedaily.go L263](file://internal/app/usagedaily.go#L263)。
3. `writeUsageSrcRows` [usagedaily.go L269](file://internal/app/usagedaily.go#L269)。接收者 `*App`。签名 `func(srcMap map[usageSrcKey]*usageSrcAgg) (int, bool)`。遍历 `srcMap` 时 [usagedaily.go L272](file://internal/app/usagedaily.go#L272)。调用 `a.DB.Exec`。末尾为 `return n, failed` [usagedaily.go L301](file://internal/app/usagedaily.go#L301)。
4. `Exec` [mydb.go L136](file://internal/mydb/mydb.go#L136)。目标定义位于本组之外。
- **变更影响** 若调整 `Exec`，还需检查 `writeUsageModelRows` 在 [usagedaily.go L325](file://internal/app/usagedaily.go#L325) 的调用。

```mermaid
flowchart TD
 F0["UsageDailyFlush · usagedaily.go L92"]
 F0 -->|调用 L124| F1["flushUsageBucket · usagedaily.go L254"]
 F1 -->|调用 L256| F2["writeUsageSrcRows · usagedaily.go L269"]
 F2 -->|调用 L279| F3["Exec · mydb.go L136"]
```

**图表来源** [usagedaily.go L124](file://internal/app/usagedaily.go#L124)、[usagedaily.go L256](file://internal/app/usagedaily.go#L256)、[usagedaily.go L279](file://internal/app/usagedaily.go#L279)

- E1 · `UpstreamCodeOf` 在 [upstream_code.go L78](file://internal/app/upstream_code.go#L78) 调用 `unescapeJSONText`，目标定义见 [upstream_queue.go L38](file://internal/app/upstream_queue.go#L38)。
- E2 · `codeInObject` 在 [upstream_code.go L122](file://internal/app/upstream_code.go#L122) 调用 `codeInObject`，目标定义见 [upstream_code.go L116](file://internal/app/upstream_code.go#L116)。
- E3 · `upstreamCodeFromText` 在 [upstream_code.go L161](file://internal/app/upstream_code.go#L161) 调用 `codeScalar`，目标定义见 [upstream_code.go L180](file://internal/app/upstream_code.go#L180)。
- E4 · `codeScalar` 在 [upstream_code.go L186](file://internal/app/upstream_code.go#L186) 调用 `trimNumStr`，目标定义见 [workbuddy_probe.go L578](file://internal/app/workbuddy_probe.go#L578)。
- E5 · `UpstreamCodePair` 在 [upstream_code_norm.go L90](file://internal/app/upstream_code_norm.go#L90) 调用 `UpstreamCodeOf`，目标定义见 [upstream_code.go L72](file://internal/app/upstream_code.go#L72)。
- E6 · `StripUnsupportedFields` 在 [upstream_fields.go L134](file://internal/app/upstream_fields.go#L134) 调用 `copyMap`，目标定义见 [auth.go L279](file://internal/app/auth.go#L279)。
- E7 · `unsupportedFieldsKey` 在 [upstream_fields.go L143](file://internal/app/upstream_fields.go#L143) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E8 · `markUnsupportedFields` 在 [upstream_fields.go L154](file://internal/app/upstream_fields.go#L154) 调用 `unsupportedFieldsKey`，目标定义见 [upstream_fields.go L142](file://internal/app/upstream_fields.go#L142)。
- E9 · `UnsupportedFields` 在 [upstream_fields.go L180](file://internal/app/upstream_fields.go#L180) 调用 `Get`，目标定义见 [redis.go L214](file://internal/redisclient/redis.go#L214)。
- E10 · `PreStripKnownFields` 在 [upstream_fields.go L207](file://internal/app/upstream_fields.go#L207) 调用 `UnsupportedFields`，目标定义见 [upstream_fields.go L176](file://internal/app/upstream_fields.go#L176)。
- E11 · `UpstreamQueueSignal` 在 [upstream_queue.go L71](file://internal/app/upstream_queue.go#L71) 调用 `firstSeconds`，目标定义见 [upstream_queue.go L81](file://internal/app/upstream_queue.go#L81)。
- E12 · `QueueCooldownMark` 在 [upstream_queue.go L113](file://internal/app/upstream_queue.go#L113) 调用 `KeyCooldownMark`，目标定义见 [cooldown.go L316](file://internal/app/cooldown.go#L316)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `UpstreamCodeOf` 在 [upstream_code.go L73](file://internal/app/upstream_code.go#L73) 判断 `len(body) == 0`。该分支执行 `return ""`，见 [upstream_code.go L74](file://internal/app/upstream_code.go#L74)。
- `NormalizeUpstreamCode` 在 [upstream_code_norm.go L65](file://internal/app/upstream_code_norm.go#L65) 判断 `raw == ""`。该分支执行 `return ""`，见 [upstream_code_norm.go L66](file://internal/app/upstream_code_norm.go#L66)。
- `isThinkingStripField` 在 [upstream_fields.go L114](file://internal/app/upstream_fields.go#L114) 判断 `thinkingStripFields[f]`。该分支执行 `return true`，见 [upstream_fields.go L115](file://internal/app/upstream_fields.go#L115)。
- `firstSeconds` 在 [upstream_queue.go L83](file://internal/app/upstream_queue.go#L83) 判断 `len(m) != 2`。该分支执行 `return 0`，见 [upstream_queue.go L84](file://internal/app/upstream_queue.go#L84)。
- `guardedDialContext` 在 [urlguard.go L112](file://internal/app/urlguard.go#L112) 判断 `err != nil`。该分支执行 `return nil, err`，见 [urlguard.go L113](file://internal/app/urlguard.go#L113)。
- `UsageDailyAdd` 在 [usagedaily.go L36](file://internal/app/usagedaily.go#L36) 判断 `a.Redis == nil`。该分支执行 `return`，见 [usagedaily.go L37](file://internal/app/usagedaily.go#L37)。
- `SendUserAuthMail` 在 [userauth_mail.go L42](file://internal/app/userauth_mail.go#L42) 判断 `err != nil`。该分支执行 `return err`，见 [userauth_mail.go L43](file://internal/app/userauth_mail.go#L43)。
- `splitRemoteAuthKey` 在 [userauth_remote.go L57](file://internal/app/userauth_remote.go#L57) 判断 `!found || prefix == "" || secret == ""`。该分支执行 `return "", "", false`，见 [userauth_remote.go L58](file://internal/app/userauth_remote.go#L58)。
- `UpstreamCodeOf` 在 [upstream_code.go L84](file://internal/app/upstream_code.go#L84) 判断 `!isGatewayStatusCode(c)`。该分支执行 `return c`，见 [upstream_code.go L85](file://internal/app/upstream_code.go#L85)。
- `NormalizeUpstreamCode` 在 [upstream_code_norm.go L77](file://internal/app/upstream_code_norm.go#L77) 判断 `strings.Contains(low, n)`。该分支执行 `return rule.code`，见 [upstream_code_norm.go L78](file://internal/app/upstream_code_norm.go#L78)。
- `StripUnsupportedFields` 在 [upstream_fields.go L131](file://internal/app/upstream_fields.go#L131) 判断 `len(removed) == 0`。该分支执行 `return nil, nil`，见 [upstream_fields.go L132](file://internal/app/upstream_fields.go#L132)。
- `firstSeconds` 在 [upstream_queue.go L87](file://internal/app/upstream_queue.go#L87) 判断 `err != nil || n < 0`。该分支执行 `return 0`，见 [upstream_queue.go L88](file://internal/app/upstream_queue.go#L88)。


**章节来源** [usagedaily.go L92](file://internal/app/usagedaily.go#L92)、[mydb.go L136](file://internal/mydb/mydb.go#L136)、[upstream_code.go L78](file://internal/app/upstream_code.go#L78)

## 依赖分析

实际读到 19 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `bytes` — [userauth_mail.go](file://internal/app/userauth_mail.go)
- `context` — [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)
- `crypto/hmac` — [userauth_remote.go](file://internal/app/userauth_remote.go)
- `crypto/sha512` — [userauth_remote.go](file://internal/app/userauth_remote.go)
- `encoding/hex` — [userauth_remote.go](file://internal/app/userauth_remote.go)
- `encoding/json` — [upstream_code.go](file://internal/app/upstream_code.go)
- `errors` — [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)
- `fmt` — [userauth_mail.go](file://internal/app/userauth_mail.go)
- `io` — [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)
- `log` — [upstream_queue.go](file://internal/app/upstream_queue.go)
- `net` — [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)
- `net/http` — [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)

### 来自其他分组的调用

- I1 · `runMaintenance` 在 [maintenance.go L154](file://cmd/aiapigo/maintenance.go#L154) 调用 `UsageDailyBackfill`，目标定义见 [usagedaily.go L347](file://internal/app/usagedaily.go#L347)。
- I2 · `FetchAvatarImage` 在 [avatar_review.go L97](file://internal/app/avatar_review.go#L97) 调用 `urlHostIsPrivate`，目标定义见 [urlguard.go L62](file://internal/app/urlguard.go#L62)。
- I3 · `ModerateAvatarAI` 在 [avatar_review.go L137](file://internal/app/avatar_review.go#L137) 调用 `urlHostIsPrivate`，目标定义见 [urlguard.go L62](file://internal/app/urlguard.go#L62)。
- I4 · `SubmitContribution` 在 [contrib.go L88](file://internal/app/contrib.go#L88) 调用 `UrlGuardError`，目标定义见 [urlguard.go L27](file://internal/app/urlguard.go#L27)。
- I5 · `CtxOverflowDetected` 在 [ctxoverflow.go L18](file://internal/app/ctxoverflow.go#L18) 调用 `NormalizeUpstreamCode`，目标定义见 [upstream_code_norm.go L64](file://internal/app/upstream_code_norm.go#L64)。
- I6 · `attempt` 在 [failover.go L824](file://internal/app/failover.go#L824) 调用 `UpstreamCodePair`，目标定义见 [upstream_code_norm.go L89](file://internal/app/upstream_code_norm.go#L89)。


**章节来源** [userauth_mail.go](file://internal/app/userauth_mail.go)、[upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)、[userauth_remote.go](file://internal/app/userauth_remote.go)

## 性能考虑

在本范围发出的调用边中，`stripText` 被指向 7 次，定义见 [workbuddy_gatephrase.go L108](file://internal/app/workbuddy_gatephrase.go#L108)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [workbuddy_gatephrase.go L108](file://internal/app/workbuddy_gatephrase.go#L108)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [upstream_code.go](file://internal/app/upstream_code.go)、[upstream_code_norm.go](file://internal/app/upstream_code_norm.go)、[upstream_fields.go](file://internal/app/upstream_fields.go)
