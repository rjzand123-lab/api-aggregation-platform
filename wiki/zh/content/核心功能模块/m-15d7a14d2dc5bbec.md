# `internal/app · 66`

<cite>
**本文引用的文件**

- [workbuddy_effort_alias.go](file://internal/app/workbuddy_effort_alias.go)
- [workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)
- [workbuddy_gatephrase.go](file://internal/app/workbuddy_gatephrase.go)
- [workbuddy_login.go](file://internal/app/workbuddy_login.go)
- [workbuddy_probe.go](file://internal/app/workbuddy_probe.go)
- [workbuddy_probe_effort.go](file://internal/app/workbuddy_probe_effort.go)
- [workbuddy_refresh.go](file://internal/app/workbuddy_refresh.go)
- [workbuddy_refresh_loop.go](file://internal/app/workbuddy_refresh_loop.go)
- [workbuddy_tps_probe.go](file://internal/app/workbuddy_tps_probe.go)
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

`internal/app · 66` 覆盖 12 个文件，共 1855 行，其中按路径识别的测试文件有 3 个。文件类型分布为 go 12 个。图谱记录了 59 个符号定义和 164 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [workbuddy_effort_alias.go](file://internal/app/workbuddy_effort_alias.go)、[workbuddy_effort_alias_test.go](file://internal/app/workbuddy_effort_alias_test.go)、[workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)

## 核心组件

### 文件自述（首行摘录）

- [workbuddy_effort_alias.go L1](file://internal/app/workbuddy_effort_alias.go#L1) · `WorkBuddy 思考档位换名（网关对外档位 → 上游真实档位名）。`
- [workbuddy_gateextras.go L1](file://internal/app/workbuddy_gateextras.go#L1) · `本文件承载 WorkBuddy 渠道校验指纹规则的**热加载**部分。`
- [workbuddy_gatephrase.go L1](file://internal/app/workbuddy_gatephrase.go#L1) · `本文件承载 WorkBuddy 上游「渠道校验」（业务码 11-128）的提示词指纹改写表。`
- [workbuddy_probe.go L1](file://internal/app/workbuddy_probe.go#L1) · `WorkBuddy 渠道探活：模型目录、积分、签到。`
- [workbuddy_probe_effort.go L1](file://internal/app/workbuddy_probe_effort.go#L1) · `WorkBuddy 思考档位实测（哨兵拒绝法）。`
- [workbuddy_refresh.go L1](file://internal/app/workbuddy_refresh.go#L1) · `WorkBuddy token 刷新（protocol=workbuddy 专用）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [workbuddy_effort_alias.go](file://internal/app/workbuddy_effort_alias.go) | go · 44 | `workbuddyNormalizeEffort` [workbuddy_effort_alias.go L36](file://internal/app/workbuddy_effort_alias.go#L36) |
| [workbuddy_effort_alias_test.go](file://internal/app/workbuddy_effort_alias_test.go)（测试） | go · 42 | `TestWorkBuddyNormalizeEffort` [workbuddy_effort_alias_test.go L6](file://internal/app/workbuddy_effort_alias_test.go#L6)、`TestWorkBuddyNormalizeEffortNoField` [workbuddy_effort_alias_test.go L27](file://internal/app/workbuddy_effort_alias_test.go#L27)、`TestWorkBuddyNormalizeEffortNonString` [workbuddy_effort_alias_test.go L36](file://internal/app/workbuddy_effort_alias_test.go#L36) |
| [workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go) | go · 100 | `parseWorkbuddyGateExtras` [workbuddy_gateextras.go L42](file://internal/app/workbuddy_gateextras.go#L42)、`workbuddyGateTable` [workbuddy_gateextras.go L81](file://internal/app/workbuddy_gateextras.go#L81) |
| [workbuddy_gatephrase.go](file://internal/app/workbuddy_gatephrase.go) | go · 150 | `stripText` [workbuddy_gatephrase.go L108](file://internal/app/workbuddy_gatephrase.go#L108)、`stripContent` [workbuddy_gatephrase.go L131](file://internal/app/workbuddy_gatephrase.go#L131) |
| [workbuddy_login.go](file://internal/app/workbuddy_login.go) | go · 191 | `workbuddyLoginBase` [workbuddy_login.go L22](file://internal/app/workbuddy_login.go#L22)、`workbuddyLoginOrigin` [workbuddy_login.go L30](file://internal/app/workbuddy_login.go#L30)、`workbuddyLoginHeaders` [workbuddy_login.go L41](file://internal/app/workbuddy_login.go#L41)、`workbuddyLoginCall` [workbuddy_login.go L71](file://internal/app/workbuddy_login.go#L71) |
| [workbuddy_probe.go](file://internal/app/workbuddy_probe.go) | go · 597 | `workbuddyBillingBase` [workbuddy_probe.go L18](file://internal/app/workbuddy_probe.go#L18)、`workbuddyBillingHeaders` [workbuddy_probe.go L30](file://internal/app/workbuddy_probe.go#L30)、`workbuddyCatalogHeaders` [workbuddy_probe.go L73](file://internal/app/workbuddy_probe.go#L73)、`WorkBuddyProbeModels` [workbuddy_probe.go L117](file://internal/app/workbuddy_probe.go#L117) |
| [workbuddy_probe_effort.go](file://internal/app/workbuddy_probe_effort.go) | go · 188 | `workbuddyProbeSend` [workbuddy_probe_effort.go L32](file://internal/app/workbuddy_probe_effort.go#L32)、`workbuddyProbeAccepted` [workbuddy_probe_effort.go L68](file://internal/app/workbuddy_probe_effort.go#L68)、`workbuddyProbeIsEffortRejection` [workbuddy_probe_effort.go L96](file://internal/app/workbuddy_probe_effort.go#L96)、`workbuddyProbeSentinel` [workbuddy_probe_effort.go L115](file://internal/app/workbuddy_probe_effort.go#L115) |
| [workbuddy_promo_busy_test.go](file://internal/app/workbuddy_promo_busy_test.go)（测试） | go · 40 | `TestWorkBuddyAttachPromos` [workbuddy_promo_busy_test.go L6](file://internal/app/workbuddy_promo_busy_test.go#L6)、`TestWorkBuddyParseBusyLevels` [workbuddy_promo_busy_test.go L31](file://internal/app/workbuddy_promo_busy_test.go#L31) |
| [workbuddy_refresh.go](file://internal/app/workbuddy_refresh.go) | go · 183 | `sha256Sum` [workbuddy_refresh.go L27](file://internal/app/workbuddy_refresh.go#L27)、`workbuddyRefreshHeaders` [workbuddy_refresh.go L44](file://internal/app/workbuddy_refresh.go#L44)、`workbuddyRefreshToken` [workbuddy_refresh.go L64](file://internal/app/workbuddy_refresh.go#L64)、`WorkBuddyRefresh` [workbuddy_refresh.go L122](file://internal/app/workbuddy_refresh.go#L122) |
| [workbuddy_refresh_loop.go](file://internal/app/workbuddy_refresh_loop.go) | go · 119 | `RefreshWorkBuddyTokens` [workbuddy_refresh_loop.go L30](file://internal/app/workbuddy_refresh_loop.go#L30)、`maybeRefreshWorkBuddy` [workbuddy_refresh_loop.go L90](file://internal/app/workbuddy_refresh_loop.go#L90)、`workbuddyShouldRefresh` [workbuddy_refresh_loop.go L98](file://internal/app/workbuddy_refresh_loop.go#L98)、`invalidateSourceKeys` [workbuddy_refresh_loop.go L109](file://internal/app/workbuddy_refresh_loop.go#L109) |
| [workbuddy_tps_probe.go](file://internal/app/workbuddy_tps_probe.go) | go · 173 | `workbuddyProbeMessages` [workbuddy_tps_probe.go L25](file://internal/app/workbuddy_tps_probe.go#L25)、`WorkBuddyProbeModel` [workbuddy_tps_probe.go L34](file://internal/app/workbuddy_tps_probe.go#L34)、`workbuddyTpsBody` [workbuddy_tps_probe.go L79](file://internal/app/workbuddy_tps_probe.go#L79)、`WorkBuddyMeasureTps` [workbuddy_tps_probe.go L91](file://internal/app/workbuddy_tps_probe.go#L91) |
| [workbuddy_tps_probe_test.go](file://internal/app/workbuddy_tps_probe_test.go)（测试） | go · 28 | `TestWorkBuddyParseSseUsageTokens` [workbuddy_tps_probe_test.go L9](file://internal/app/workbuddy_tps_probe_test.go#L9)、`TestWorkBuddyTpsBody` [workbuddy_tps_probe_test.go L23](file://internal/app/workbuddy_tps_probe_test.go#L23) |


**章节来源** [workbuddy_effort_alias.go L1](file://internal/app/workbuddy_effort_alias.go#L1)、[workbuddy_gateextras.go L1](file://internal/app/workbuddy_gateextras.go#L1)、[workbuddy_gatephrase.go L1](file://internal/app/workbuddy_gatephrase.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["workbuddyGateTable · workbuddy_gateextras.go L81"]
 N2["SettingGet · settings.go L15"]
 N1 -->|L82| N2
 N3["stripContent · workbuddy_gatephrase.go L131"]
 N4["stripText · workbuddy_gatephrase.go L108"]
 N3 -->|L134| N4
 N5["workbuddyLoginHeaders · workbuddy_login.go L41"]
 N6["workbuddyLoginOrigin · workbuddy_login.go L30"]
 N5 -->|L42| N6
 N7["workbuddyLoginCall · workbuddy_login.go L71"]
 N7 -->|L72| N5
 N8["WorkBuddyLoginStart · workbuddy_login.go L98"]
 N9["workbuddyLoginBase · workbuddy_login.go L22"]
 N8 -->|L103| N9
 N10["WorkBuddyLoginPoll · workbuddy_login.go L128"]
 N11["workbuddyStateOK · workbuddy_login.go L180"]
 N10 -->|L134| N11
 N12["workbuddyBillingBase · workbuddy_probe.go L18"]
 N13["WorkBuddyRegion · workbuddy.go L131"]
 N12 -->|L19| N13
 N14["workbuddyBillingHeaders · workbuddy_probe.go L30"]
 N15["WorkBuddyOrigin · workbuddy.go L140"]
 N14 -->|L31| N15
```

**图表来源** [workbuddy_gateextras.go L82](file://internal/app/workbuddy_gateextras.go#L82)、[workbuddy_gatephrase.go L134](file://internal/app/workbuddy_gatephrase.go#L134)、[workbuddy_login.go L42](file://internal/app/workbuddy_login.go#L42)、[workbuddy_login.go L72](file://internal/app/workbuddy_login.go#L72)、[workbuddy_login.go L103](file://internal/app/workbuddy_login.go#L103)、[workbuddy_login.go L134](file://internal/app/workbuddy_login.go#L134)、[workbuddy_probe.go L19](file://internal/app/workbuddy_probe.go#L19)、[workbuddy_probe.go L31](file://internal/app/workbuddy_probe.go#L31)


**章节来源** [workbuddy_gateextras.go L82](file://internal/app/workbuddy_gateextras.go#L82)、[workbuddy_gatephrase.go L134](file://internal/app/workbuddy_gatephrase.go#L134)、[workbuddy_login.go L42](file://internal/app/workbuddy_login.go#L42)

## 详细分析

从本组文件可追踪到 15 个其他分组，另有 54 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `maybeRefreshWorkBuddy` 到 `Del`

1. `maybeRefreshWorkBuddy` [workbuddy_refresh_loop.go L90](file://internal/app/workbuddy_refresh_loop.go#L90)。接收者 `*Scheduler`。签名 `func()`。并发调用见 `s.app.RefreshWorkBuddyTokens(false)`。
2. `RefreshWorkBuddyTokens` [workbuddy_refresh_loop.go L30](file://internal/app/workbuddy_refresh_loop.go#L30)。接收者 `*App`。签名 `func(force bool) (okN, failN int)`。遍历 `rows` 时 [workbuddy_refresh_loop.go L56](file://internal/app/workbuddy_refresh_loop.go#L56)，遍历 `a.SourceKeysEnabled(sid)` 时 [workbuddy_refresh_loop.go L58](file://internal/app/workbuddy_refresh_loop.go#L58)。调用见 `fresh := a.WorkBuddyRefresh(cred, kid)`。局部判断 `a == nil || a.DB == nil || a.Redis == nil` [workbuddy_refresh_loop.go L31](file://internal/app/workbuddy_refresh_loop.go#L31)，成立时执行 `return 0, 0` [workbuddy_refresh_loop.go L32](file://internal/app/workbuddy_refresh_loop.go#L32)。
3. `WorkBuddyRefresh` [workbuddy_refresh.go L122](file://internal/app/workbuddy_refresh.go#L122)。接收者 `*App`。签名 `func(c *WorkBuddyCred, sourceKeyID int) *WorkBuddyCred`。调用位于 `sid > 0` 成立的分支 [workbuddy_refresh.go L148](file://internal/app/workbuddy_refresh.go#L148)。调用见 `a.invalidateSourceKeys(sid)`。局部判断 `c == nil` [workbuddy_refresh.go L123](file://internal/app/workbuddy_refresh.go#L123)，成立时执行 `return nil` [workbuddy_refresh.go L124](file://internal/app/workbuddy_refresh.go#L124)。
4. `invalidateSourceKeys` [workbuddy_refresh_loop.go L109](file://internal/app/workbuddy_refresh_loop.go#L109)。接收者 `*App`。签名 `func(sourceID int)`。调用位于 `a.Redis != nil` 成立的分支 [workbuddy_refresh_loop.go L113](file://internal/app/workbuddy_refresh_loop.go#L113)。调用 `a.Redis.Del`。局部判断 `a == nil || sourceID <= 0` [workbuddy_refresh_loop.go L110](file://internal/app/workbuddy_refresh_loop.go#L110)，成立时执行 `return` [workbuddy_refresh_loop.go L111](file://internal/app/workbuddy_refresh_loop.go#L111)。
5. `Del` [redis.go L236](file://internal/redisclient/redis.go#L236)。目标定义位于本组之外。
- **变更影响** 若调整 `WorkBuddyRefresh`，还需检查 `workbuddyRetryCredential` 在 [workbuddy_refresh.go L176](file://internal/app/workbuddy_refresh.go#L176) 的调用。

```mermaid
flowchart TD
 F0["maybeRefreshWorkBuddy · workbuddy_refresh_loop.go L90"]
 F0 -->|调用 L91| F1["RefreshWorkBuddyTokens · workbuddy_refresh_loop.go L30"]
 F1 -->|调用 L70| F2["WorkBuddyRefresh · workbuddy_refresh.go L122"]
 F2 -->|调用 L149| F3["invalidateSourceKeys · workbuddy_refresh_loop.go L109"]
 F3 -->|调用 L114| F4["Del · redis.go L236"]
```

**图表来源** [workbuddy_refresh_loop.go L91](file://internal/app/workbuddy_refresh_loop.go#L91)、[workbuddy_refresh_loop.go L70](file://internal/app/workbuddy_refresh_loop.go#L70)、[workbuddy_refresh.go L149](file://internal/app/workbuddy_refresh.go#L149)、[workbuddy_refresh_loop.go L114](file://internal/app/workbuddy_refresh_loop.go#L114)

- E1 · `workbuddyGateTable` 在 [workbuddy_gateextras.go L82](file://internal/app/workbuddy_gateextras.go#L82) 调用 `SettingGet`，目标定义见 [settings.go L15](file://internal/app/settings.go#L15)。
- E2 · `stripContent` 在 [workbuddy_gatephrase.go L134](file://internal/app/workbuddy_gatephrase.go#L134) 调用 `stripText`，目标定义见 [workbuddy_gatephrase.go L108](file://internal/app/workbuddy_gatephrase.go#L108)。
- E3 · `workbuddyLoginHeaders` 在 [workbuddy_login.go L42](file://internal/app/workbuddy_login.go#L42) 调用 `workbuddyLoginOrigin`，目标定义见 [workbuddy_login.go L30](file://internal/app/workbuddy_login.go#L30)。
- E4 · `workbuddyLoginCall` 在 [workbuddy_login.go L72](file://internal/app/workbuddy_login.go#L72) 调用 `workbuddyLoginHeaders`，目标定义见 [workbuddy_login.go L41](file://internal/app/workbuddy_login.go#L41)。
- E5 · `WorkBuddyLoginStart` 在 [workbuddy_login.go L103](file://internal/app/workbuddy_login.go#L103) 调用 `workbuddyLoginBase`，目标定义见 [workbuddy_login.go L22](file://internal/app/workbuddy_login.go#L22)。
- E6 · `WorkBuddyLoginPoll` 在 [workbuddy_login.go L134](file://internal/app/workbuddy_login.go#L134) 调用 `workbuddyStateOK`，目标定义见 [workbuddy_login.go L180](file://internal/app/workbuddy_login.go#L180)。
- E7 · `workbuddyBillingBase` 在 [workbuddy_probe.go L19](file://internal/app/workbuddy_probe.go#L19) 调用 `WorkBuddyRegion`，目标定义见 [workbuddy.go L131](file://internal/app/workbuddy.go#L131)。
- E8 · `workbuddyBillingHeaders` 在 [workbuddy_probe.go L31](file://internal/app/workbuddy_probe.go#L31) 调用 `WorkBuddyOrigin`，目标定义见 [workbuddy.go L140](file://internal/app/workbuddy.go#L140)。
- E9 · `WorkBuddyProbeModels` 在 [workbuddy_probe.go L118](file://internal/app/workbuddy_probe.go#L118) 调用 `WorkBuddyProbeModelsRich`，目标定义见 [workbuddy_probe.go L130](file://internal/app/workbuddy_probe.go#L130)。
- E10 · `WorkBuddyProbeModelsRich` 在 [workbuddy_probe.go L131](file://internal/app/workbuddy_probe.go#L131) 调用 `WorkBuddyParseCredential`，目标定义见 [workbuddy.go L65](file://internal/app/workbuddy.go#L65)。
- E11 · `extractModelItems` 在 [workbuddy_probe.go L240](file://internal/app/workbuddy_probe.go#L240) 调用 `mapOfAny`，目标定义见 [workbuddy_probe.go L191](file://internal/app/workbuddy_probe.go#L191)。
- E12 · `workbuddyAttachPromos` 在 [workbuddy_probe.go L303](file://internal/app/workbuddy_probe.go#L303) 调用 `workbuddyBadgeLabel`，目标定义见 [workbuddy_probe.go L336](file://internal/app/workbuddy_probe.go#L336)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `workbuddyNormalizeEffort` 在 [workbuddy_effort_alias.go L38](file://internal/app/workbuddy_effort_alias.go#L38) 判断 `!ok`。该分支执行 `return`，见 [workbuddy_effort_alias.go L39](file://internal/app/workbuddy_effort_alias.go#L39)。
- `workbuddyGateTable` 在 [workbuddy_gateextras.go L86](file://internal/app/workbuddy_gateextras.go#L86) 判断 `gateTableSet && raw == gateTableRaw`。该分支执行 `return gateTableCur`，见 [workbuddy_gateextras.go L87](file://internal/app/workbuddy_gateextras.go#L87)。
- `stripText` 在 [workbuddy_gatephrase.go L109](file://internal/app/workbuddy_gatephrase.go#L109) 判断 `text == ""`。该分支执行 `return text`，见 [workbuddy_gatephrase.go L110](file://internal/app/workbuddy_gatephrase.go#L110)。
- `workbuddyStateOK` 在 [workbuddy_login.go L182](file://internal/app/workbuddy_login.go#L182) 判断 `len(s) < 20 || len(s) > 64`。该分支执行 `return false`，见 [workbuddy_login.go L183](file://internal/app/workbuddy_login.go#L183)。
- `WorkBuddyProbeModels` 在 [workbuddy_probe.go L119](file://internal/app/workbuddy_probe.go#L119) 判断 `errMsg != ""`。该分支执行 `return nil, url, errMsg`，见 [workbuddy_probe.go L120](file://internal/app/workbuddy_probe.go#L120)。
- `workbuddyProbeSend` 在 [workbuddy_probe_effort.go L58](file://internal/app/workbuddy_probe_effort.go#L58) 判断 `res.Err != nil`。该分支执行 `return 0, "", res.Err.Error()`，见 [workbuddy_probe_effort.go L59](file://internal/app/workbuddy_probe_effort.go#L59)。
- `workbuddyRefreshToken` 在 [workbuddy_refresh.go L65](file://internal/app/workbuddy_refresh.go#L65) 判断 `c.RefreshToken == ""`。该分支执行 `return nil`，见 [workbuddy_refresh.go L66](file://internal/app/workbuddy_refresh.go#L66)。
- `RefreshWorkBuddyTokens` 在 [workbuddy_refresh_loop.go L31](file://internal/app/workbuddy_refresh_loop.go#L31) 判断 `a == nil || a.DB == nil || a.Redis == nil`。该分支执行 `return 0, 0`，见 [workbuddy_refresh_loop.go L32](file://internal/app/workbuddy_refresh_loop.go#L32)。
- `workbuddyMedian` 在 [workbuddy_tps_probe.go L164](file://internal/app/workbuddy_tps_probe.go#L164) 判断 `len(v) == 0`。该分支执行 `return 0`，见 [workbuddy_tps_probe.go L165](file://internal/app/workbuddy_tps_probe.go#L165)。
- `workbuddyStateOK` 在 [workbuddy_login.go L186](file://internal/app/workbuddy_login.go#L186) 判断 `(r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') && r != '-'`。该分支执行 `return false`，见 [workbuddy_login.go L187](file://internal/app/workbuddy_login.go#L187)。
- `workbuddyParseCredits` 在 [workbuddy_probe.go L174](file://internal/app/workbuddy_probe.go#L174) 判断 `t == ""`。该分支执行 `return nil`，见 [workbuddy_probe.go L175](file://internal/app/workbuddy_probe.go#L175)。
- `workbuddyProbeAccepted` 在 [workbuddy_probe_effort.go L69](file://internal/app/workbuddy_probe_effort.go#L69) 判断 `httpCode < 200 || httpCode >= 300`。该分支执行 `return false`，见 [workbuddy_probe_effort.go L70](file://internal/app/workbuddy_probe_effort.go#L70)。


**章节来源** [workbuddy_refresh_loop.go L90](file://internal/app/workbuddy_refresh_loop.go#L90)、[workbuddy_refresh.go L122](file://internal/app/workbuddy_refresh.go#L122)、[redis.go L236](file://internal/redisclient/redis.go#L236)

## 依赖分析

实际读到 13 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `crypto/sha256` — [workbuddy_refresh.go](file://internal/app/workbuddy_refresh.go)
- `encoding/json` — [workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)
- `log` — [workbuddy_refresh.go](file://internal/app/workbuddy_refresh.go)
- `math` — [workbuddy_tps_probe.go](file://internal/app/workbuddy_tps_probe.go)
- `net/http` — [workbuddy_login.go](file://internal/app/workbuddy_login.go)
- `net/url` — [workbuddy_login.go](file://internal/app/workbuddy_login.go)
- `regexp` — [workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)
- `sort` — [workbuddy_tps_probe.go](file://internal/app/workbuddy_tps_probe.go)
- `strconv` — [workbuddy_login.go](file://internal/app/workbuddy_login.go)
- `strings` — [workbuddy_effort_alias.go](file://internal/app/workbuddy_effort_alias.go)
- `sync` — [workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)
- `testing` — [workbuddy_effort_alias_test.go](file://internal/app/workbuddy_effort_alias_test.go)

### 来自其他分组的调用

- I1 · `TestDiagWBDeepseek` 在 [diag_wb_ds_test.go L29](file://internal/app/diag_wb_ds_test.go#L29) 调用 `workbuddyBillingHeaders`，目标定义见 [workbuddy_probe.go L30](file://internal/app/workbuddy_probe.go#L30)。
- I2 · `attempt` 在 [failover.go L782](file://internal/app/failover.go#L782) 调用 `workbuddyRetryCredential`，目标定义见 [workbuddy_refresh.go L171](file://internal/app/workbuddy_refresh.go#L171)。
- I3 · `KiroRefreshToken` 在 [kiro_upstream.go L313](file://internal/app/kiro_upstream.go#L313) 调用 `forwardRaw`，目标定义见 [workbuddy_refresh.go L156](file://internal/app/workbuddy_refresh.go#L156)。
- I4 · `probeRelayModels` 在 [probe_relay.go L24](file://internal/app/probe_relay.go#L24) 调用 `WorkBuddyProbeModelsRich`，目标定义见 [workbuddy_probe.go L130](file://internal/app/workbuddy_probe.go#L130)。
- I5 · `RelayCreditsStillAvailable` 在 [quota_credit_recheck.go L35](file://internal/app/quota_credit_recheck.go#L35) 调用 `trimNumStr`，目标定义见 [workbuddy_probe.go L578](file://internal/app/workbuddy_probe.go#L578)。
- I6 · `RelayCreditsClearQuotaLock` 在 [quota_credit_recheck.go L64](file://internal/app/quota_credit_recheck.go#L64) 调用 `trimNumStr`，目标定义见 [workbuddy_probe.go L578](file://internal/app/workbuddy_probe.go#L578)。


**章节来源** [workbuddy_refresh.go](file://internal/app/workbuddy_refresh.go)、[workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)、[workbuddy_tps_probe.go](file://internal/app/workbuddy_tps_probe.go)

## 性能考虑

在本范围发出的调用边中，`strOf` 被指向 18 次，定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L153](file://internal/app/tiers.go#L153)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [workbuddy_effort_alias.go](file://internal/app/workbuddy_effort_alias.go)、[workbuddy_effort_alias_test.go](file://internal/app/workbuddy_effort_alias_test.go)、[workbuddy_gateextras.go](file://internal/app/workbuddy_gateextras.go)
