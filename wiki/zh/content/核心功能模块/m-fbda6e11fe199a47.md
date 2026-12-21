# `internal/app · 64`

<cite>
**本文引用的文件**

- [upstream.go](file://internal/app/upstream.go)
- [upstream_code.go](file://internal/app/upstream_code.go)
- [upstream_code_norm.go](file://internal/app/upstream_code_norm.go)
- [upstream_fields.go](file://internal/app/upstream_fields.go)
- [upstream_queue.go](file://internal/app/upstream_queue.go)
- [urlguard.go](file://internal/app/urlguard.go)
- [usagedaily.go](file://internal/app/usagedaily.go)
- [userauth_mail.go](file://internal/app/userauth_mail.go)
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

`internal/app · 64` 覆盖 12 个文件，共 2515 行，其中按路径识别的测试文件有 4 个。文件类型分布为 go 12 个。图谱记录了 84 个符号定义和 181 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [upstream.go](file://internal/app/upstream.go)、[upstream_code.go](file://internal/app/upstream_code.go)、[upstream_code_norm.go](file://internal/app/upstream_code_norm.go)

## 核心组件

### 文件自述（首行摘录）

- [upstream.go L1](file://internal/app/upstream.go#L1) · `上游转发：请求组装、单次转发、流式接管、失败换源。`
- [upstream_code.go L1](file://internal/app/upstream_code.go#L1) · `上游业务错误码的提取与归一（客户端可见错误码的来源）。`
- [upstream_code_norm.go L1](file://internal/app/upstream_code_norm.go#L1) · `上游业务码的归一规则（取码见 upstream_code.go）：精确码表 → 子串规则。`
- [upstream_fields.go L1](file://internal/app/upstream_fields.go#L1) · `上游能力自适应：剥离非标准字段`
- [urlguard.go L1](file://internal/app/urlguard.go#L1) · `出站 URL 安全守卫（SSRF 防护）。`
- [usagedaily.go L1](file://internal/app/usagedaily.go#L1) · `日用量汇总：把每次请求的用量先累加到 Redis 的「分钟桶」，再由调度器`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [upstream.go](file://internal/app/upstream.go) | go · 668 | `isNoResponseTimeout` [upstream.go L25](file://internal/app/upstream.go#L25)、`header` [upstream.go L50](file://internal/app/upstream.go#L50)、`useTraeHeaderTimeout` [upstream.go L69](file://internal/app/upstream.go#L69)、`BuildRequest` [upstream.go L135](file://internal/app/upstream.go#L135) |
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


**章节来源** [upstream.go L1](file://internal/app/upstream.go#L1)、[upstream_code.go L1](file://internal/app/upstream_code.go#L1)、[upstream_code_norm.go L1](file://internal/app/upstream_code_norm.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["useTraeHeaderTimeout · upstream.go L69"]
 N2["strOf · tiers.go L153"]
 N1 -->|L70| N2
 N3["BuildRequest · upstream.go L135"]
 N4["StripTrimCtx · trimctx.go L32"]
 N3 -->|L138| N4
 N5["UpstreamNormalizeOpenAIBody · upstream.go L267"]
 N6["copyMap · auth.go L279"]
 N5 -->|L268| N6
 N7["mergeExtraHeaders · upstream.go L297"]
 N8["jsonMap · app.go L191"]
 N7 -->|L298| N8
 N9["ForwardOnce · upstream.go L347"]
 N10["ForwardOnceCtx · upstream.go L352"]
 N9 -->|L348| N10
 N11["redactURLError · redact.go L51"]
 N10 -->|L370| N11
 N12["Read · upstream.go L496"]
 N13["arm · upstream.go L475"]
 N12 -->|L497| N13
 N14["proxyHTTPClient · upstream.go L534"]
 N15["proxyURL · upstream.go L584"]
 N14 -->|L535| N15
```

**图表来源** [upstream.go L70](file://internal/app/upstream.go#L70)、[upstream.go L138](file://internal/app/upstream.go#L138)、[upstream.go L268](file://internal/app/upstream.go#L268)、[upstream.go L298](file://internal/app/upstream.go#L298)、[upstream.go L348](file://internal/app/upstream.go#L348)、[upstream.go L370](file://internal/app/upstream.go#L370)、[upstream.go L497](file://internal/app/upstream.go#L497)、[upstream.go L535](file://internal/app/upstream.go#L535)


**章节来源** [upstream.go L70](file://internal/app/upstream.go#L70)

## 详细分析

从本组文件可追踪到 24 个其他分组，另有 90 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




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

- E1 · `useTraeHeaderTimeout` 在 [upstream.go L70](file://internal/app/upstream.go#L70) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E2 · `BuildRequest` 在 [upstream.go L138](file://internal/app/upstream.go#L138) 调用 `StripTrimCtx`，目标定义见 [trimctx.go L32](file://internal/app/trimctx.go#L32)。
- E3 · `UpstreamNormalizeOpenAIBody` 在 [upstream.go L268](file://internal/app/upstream.go#L268) 调用 `copyMap`，目标定义见 [auth.go L279](file://internal/app/auth.go#L279)。
- E4 · `mergeExtraHeaders` 在 [upstream.go L298](file://internal/app/upstream.go#L298) 调用 `jsonMap`，目标定义见 [app.go L191](file://internal/app/app.go#L191)。
- E5 · `ForwardOnce` 在 [upstream.go L348](file://internal/app/upstream.go#L348) 调用 `ForwardOnceCtx`，目标定义见 [upstream.go L352](file://internal/app/upstream.go#L352)。
- E6 · `ForwardOnceCtx` 在 [upstream.go L370](file://internal/app/upstream.go#L370) 调用 `redactURLError`，目标定义见 [redact.go L51](file://internal/app/redact.go#L51)。
- E7 · `Read` 在 [upstream.go L497](file://internal/app/upstream.go#L497) 调用 `arm`，目标定义见 [upstream.go L475](file://internal/app/upstream.go#L475)。
- E8 · `proxyHTTPClient` 在 [upstream.go L535](file://internal/app/upstream.go#L535) 调用 `proxyURL`，目标定义见 [upstream.go L584](file://internal/app/upstream.go#L584)。
- E9 · `proxyURL` 在 [upstream.go L586](file://internal/app/upstream.go#L586) 调用 `get`，目标定义见 [ttlcache.go L45](file://internal/app/ttlcache.go#L45)。
- E10 · `resolveProxyURL` 在 [upstream.go L601](file://internal/app/upstream.go#L601) 调用 `SettingGet`，目标定义见 [settings.go L15](file://internal/app/settings.go#L15)。
- E11 · `UpstreamCodeOf` 在 [upstream_code.go L78](file://internal/app/upstream_code.go#L78) 调用 `unescapeJSONText`，目标定义见 [upstream_queue.go L38](file://internal/app/upstream_queue.go#L38)。
- E12 · `codeInObject` 在 [upstream_code.go L122](file://internal/app/upstream_code.go#L122) 调用 `codeInObject`，目标定义见 [upstream_code.go L116](file://internal/app/upstream_code.go#L116)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `isNoResponseTimeout` 在 [upstream.go L26](file://internal/app/upstream.go#L26) 判断 `err == nil`。该分支执行 `return false`，见 [upstream.go L27](file://internal/app/upstream.go#L27)。
- `UpstreamCodeOf` 在 [upstream_code.go L73](file://internal/app/upstream_code.go#L73) 判断 `len(body) == 0`。该分支执行 `return ""`，见 [upstream_code.go L74](file://internal/app/upstream_code.go#L74)。
- `NormalizeUpstreamCode` 在 [upstream_code_norm.go L65](file://internal/app/upstream_code_norm.go#L65) 判断 `raw == ""`。该分支执行 `return ""`，见 [upstream_code_norm.go L66](file://internal/app/upstream_code_norm.go#L66)。
- `isThinkingStripField` 在 [upstream_fields.go L114](file://internal/app/upstream_fields.go#L114) 判断 `thinkingStripFields[f]`。该分支执行 `return true`，见 [upstream_fields.go L115](file://internal/app/upstream_fields.go#L115)。
- `firstSeconds` 在 [upstream_queue.go L83](file://internal/app/upstream_queue.go#L83) 判断 `len(m) != 2`。该分支执行 `return 0`，见 [upstream_queue.go L84](file://internal/app/upstream_queue.go#L84)。
- `guardedDialContext` 在 [urlguard.go L112](file://internal/app/urlguard.go#L112) 判断 `err != nil`。该分支执行 `return nil, err`，见 [urlguard.go L113](file://internal/app/urlguard.go#L113)。
- `UsageDailyAdd` 在 [usagedaily.go L36](file://internal/app/usagedaily.go#L36) 判断 `a.Redis == nil`。该分支执行 `return`，见 [usagedaily.go L37](file://internal/app/usagedaily.go#L37)。
- `SendUserAuthMail` 在 [userauth_mail.go L42](file://internal/app/userauth_mail.go#L42) 判断 `err != nil`。该分支执行 `return err`，见 [userauth_mail.go L43](file://internal/app/userauth_mail.go#L43)。
- `isNoResponseTimeout` 在 [upstream.go L29](file://internal/app/upstream.go#L29) 判断 `errors.Is(err, context.DeadlineExceeded)`。该分支执行 `return true`，见 [upstream.go L30](file://internal/app/upstream.go#L30)。
- `UpstreamCodeOf` 在 [upstream_code.go L84](file://internal/app/upstream_code.go#L84) 判断 `!isGatewayStatusCode(c)`。该分支执行 `return c`，见 [upstream_code.go L85](file://internal/app/upstream_code.go#L85)。
- `NormalizeUpstreamCode` 在 [upstream_code_norm.go L77](file://internal/app/upstream_code_norm.go#L77) 判断 `strings.Contains(low, n)`。该分支执行 `return rule.code`，见 [upstream_code_norm.go L78](file://internal/app/upstream_code_norm.go#L78)。
- `StripUnsupportedFields` 在 [upstream_fields.go L131](file://internal/app/upstream_fields.go#L131) 判断 `len(removed) == 0`。该分支执行 `return nil, nil`，见 [upstream_fields.go L132](file://internal/app/upstream_fields.go#L132)。


**章节来源** [usagedaily.go L92](file://internal/app/usagedaily.go#L92)、[mydb.go L136](file://internal/mydb/mydb.go#L136)、[upstream.go L70](file://internal/app/upstream.go#L70)

## 依赖分析

实际读到 18 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `bytes` — [upstream.go](file://internal/app/upstream.go)
- `context` — [upstream.go](file://internal/app/upstream.go)
- `crypto/tls` — [upstream.go](file://internal/app/upstream.go)
- `encoding/json` — [upstream.go](file://internal/app/upstream.go)
- `errors` — [upstream.go](file://internal/app/upstream.go)
- `fmt` — [upstream.go](file://internal/app/upstream.go)
- `io` — [upstream.go](file://internal/app/upstream.go)
- `log` — [upstream_queue.go](file://internal/app/upstream_queue.go)
- `net` — [upstream.go](file://internal/app/upstream.go)
- `net/http` — [upstream.go](file://internal/app/upstream.go)
- `net/http/httptest` — [upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)
- `net/url` — [upstream.go](file://internal/app/upstream.go)

### 来自其他分组的调用

- I1 · `runMaintenance` 在 [maintenance.go L154](file://cmd/aiapigo/maintenance.go#L154) 调用 `UsageDailyBackfill`，目标定义见 [usagedaily.go L347](file://internal/app/usagedaily.go#L347)。
- I2 · `accountProxyClient` 在 [account_proxy.go L211](file://internal/app/account_proxy.go#L211) 调用 `proxyClientForURL`，目标定义见 [upstream.go L543](file://internal/app/upstream.go#L543)。
- I3 · `FetchAvatarImage` 在 [avatar_review.go L97](file://internal/app/avatar_review.go#L97) 调用 `urlHostIsPrivate`，目标定义见 [urlguard.go L62](file://internal/app/urlguard.go#L62)。
- I4 · `ModerateAvatarAI` 在 [avatar_review.go L137](file://internal/app/avatar_review.go#L137) 调用 `urlHostIsPrivate`，目标定义见 [urlguard.go L62](file://internal/app/urlguard.go#L62)。
- I5 · `EstTokensTools` 在 [contextbudget.go L118](file://internal/app/contextbudget.go#L118) 调用 `encodeJSON`，目标定义见 [upstream.go L335](file://internal/app/upstream.go#L335)。
- I6 · `SubmitContribution` 在 [contrib.go L88](file://internal/app/contrib.go#L88) 调用 `UrlGuardError`，目标定义见 [urlguard.go L27](file://internal/app/urlguard.go#L27)。


**章节来源** [upstream.go](file://internal/app/upstream.go)、[upstream_queue.go](file://internal/app/upstream_queue.go)、[upstream_header_timeout_test.go](file://internal/app/upstream_header_timeout_test.go)

## 性能考虑

在本范围发出的调用边中，`intOf` 被指向 10 次，定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L132](file://internal/app/tiers.go#L132)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [upstream.go](file://internal/app/upstream.go)、[upstream_code.go](file://internal/app/upstream_code.go)、[upstream_code_norm.go](file://internal/app/upstream_code_norm.go)
