# `internal/app · 44`

<cite>
**本文引用的文件**

- [quality_fields.go](file://internal/app/quality_fields.go)
- [quota.go](file://internal/app/quota.go)
- [quota_cooldown_stamp.go](file://internal/app/quota_cooldown_stamp.go)
- [quota_credit_recheck.go](file://internal/app/quota_credit_recheck.go)
- [quota_failure.go](file://internal/app/quota_failure.go)
- [quota_status.go](file://internal/app/quota_status.go)
- [qwencode.go](file://internal/app/qwencode.go)
- [rate_limit_failure.go](file://internal/app/rate_limit_failure.go)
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

`internal/app · 44` 覆盖 12 个文件，共 1711 行，其中按路径识别的测试文件有 4 个。文件类型分布为 go 12 个。图谱记录了 84 个符号定义和 233 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [quality_fields.go](file://internal/app/quality_fields.go)、[quota.go](file://internal/app/quota.go)、[quota_cooldown_stamp.go](file://internal/app/quota_cooldown_stamp.go)

## 核心组件

### 文件自述（首行摘录）

- [quality_fields.go L1](file://internal/app/quality_fields.go#L1) · `质量诊断列清单与「字段分类」（从 quality.go 拆出：原文件加分类逻辑后超 200 行）。`
- [quota.go L1](file://internal/app/quota.go#L1) · `上游「每日额度耗尽」的识别与冷却。`
- [quota_cooldown_stamp.go L1](file://internal/app/quota_cooldown_stamp.go#L1) · `额度冷却的「建立时刻」标记（2026-12-05 修复）。`
- [quota_credit_recheck.go L1](file://internal/app/quota_credit_recheck.go#L1) · `反代账号被判「额度耗尽」前先实时查一次积分：还有余额就不锁账号（2026-12-19）。`
- [quota_failure.go L1](file://internal/app/quota_failure.go#L1) · `失败收尾时补记「上游额度耗尽」冷却（2026-12-10）。`
- [quota_status.go L1](file://internal/app/quota_status.go#L1) · `额度耗尽状态的可读文案（供后台渠道列表展示）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [quality_fields.go](file://internal/app/quality_fields.go) | go · 60 | `QualityColumns` [quality_fields.go L7](file://internal/app/quality_fields.go#L7)、`QualityFeatureDrivenColumns` [quality_fields.go L43](file://internal/app/quality_fields.go#L43)、`QualityFeatureDriven` [quality_fields.go L53](file://internal/app/quality_fields.go#L53) |
| [quota.go](file://internal/app/quota.go) | go · 306 | `defaultQuotaCodes` [quota.go L18](file://internal/app/quota.go#L18)、`isLongRateLimit` [quota.go L71](file://internal/app/quota.go#L71)、`QuotaCodes` [quota.go L83](file://internal/app/quota.go#L83)、`QuotaKeywords` [quota.go L104](file://internal/app/quota.go#L104) |
| [quota_cooldown_stamp.go](file://internal/app/quota_cooldown_stamp.go) | go · 154 | `quotaCooldownStampKey` [quota_cooldown_stamp.go L43](file://internal/app/quota_cooldown_stamp.go#L43)、`QuotaCooldownMarkStamp` [quota_cooldown_stamp.go L49](file://internal/app/quota_cooldown_stamp.go#L49)、`QuotaCooldownMarkedAt` [quota_cooldown_stamp.go L63](file://internal/app/quota_cooldown_stamp.go#L63)、`QuotaCooldownClearStamp` [quota_cooldown_stamp.go L75](file://internal/app/quota_cooldown_stamp.go#L75) |
| [quota_cooldown_stamp_test.go](file://internal/app/quota_cooldown_stamp_test.go)（测试） | go · 123 | `timeNowAddSeconds` [quota_cooldown_stamp_test.go L21](file://internal/app/quota_cooldown_stamp_test.go#L21)、`TestQuotaCreditsFreshAfterMarkNoCreditsAt` [quota_cooldown_stamp_test.go L26](file://internal/app/quota_cooldown_stamp_test.go#L26)、`TestQuotaCreditsFreshAfterMarkZeroCreditsAt` [quota_cooldown_stamp_test.go L34](file://internal/app/quota_cooldown_stamp_test.go#L34)、`TestQuotaCreditsFreshAfterMarkNilRedis` [quota_cooldown_stamp_test.go L46](file://internal/app/quota_cooldown_stamp_test.go#L46) |
| [quota_credit_recheck.go](file://internal/app/quota_credit_recheck.go) | go · 65 | `RelayCreditsStillAvailable` [quota_credit_recheck.go L15](file://internal/app/quota_credit_recheck.go#L15)、`saveRelayCreditsSnapshot` [quota_credit_recheck.go L42](file://internal/app/quota_credit_recheck.go#L42)、`RelayCreditsClearQuotaLock` [quota_credit_recheck.go L58](file://internal/app/quota_credit_recheck.go#L58) |
| [quota_credit_recheck_test.go](file://internal/app/quota_credit_recheck_test.go)（测试） | go · 105 | `stubCredits` [quota_credit_recheck_test.go L6](file://internal/app/quota_credit_recheck_test.go#L6)、`TestRelayCreditsStillAvailableTrueWhenBalanceLeft` [quota_credit_recheck_test.go L13](file://internal/app/quota_credit_recheck_test.go#L13)、`TestRelayCreditsStillAvailableFalseWhenZero` [quota_credit_recheck_test.go L25](file://internal/app/quota_credit_recheck_test.go#L25)、`TestRelayCreditsStillAvailableFalseWhenQueryFails` [quota_credit_recheck_test.go L37](file://internal/app/quota_credit_recheck_test.go#L37) |
| [quota_failure.go](file://internal/app/quota_failure.go) | go · 57 | `QuotaCooldownFromFailure` [quota_failure.go L34](file://internal/app/quota_failure.go#L34) |
| [quota_failure_test.go](file://internal/app/quota_failure_test.go)（测试） | go · 80 | `TestQuotaKeywordCoversTraeQuotaPhrase` [quota_failure_test.go L13](file://internal/app/quota_failure_test.go#L13)、`TestQuotaKeywordIgnoresUnrelatedText` [quota_failure_test.go L23](file://internal/app/quota_failure_test.go#L23)、`TestQuotaCooldownFromFailureMarksKey` [quota_failure_test.go L40](file://internal/app/quota_failure_test.go#L40)、`TestQuotaCooldownFromFailureEmptyText` [quota_failure_test.go L66](file://internal/app/quota_failure_test.go#L66) |
| [quota_status.go](file://internal/app/quota_status.go) | go · 41 | `QuotaStatusOf` [quota_status.go L19](file://internal/app/quota_status.go#L19) |
| [qwencode.go](file://internal/app/qwencode.go) | go · 591 | `QwenDefaultChatURL` [qwencode.go L46](file://internal/app/qwencode.go#L46)、`QwenPKCEPair` [qwencode.go L58](file://internal/app/qwencode.go#L58)、`qwenBareTokenOK` [qwencode.go L70](file://internal/app/qwencode.go#L70)、`QwenParseCredential` [qwencode.go L86](file://internal/app/qwencode.go#L86) |
| [rate_limit_failure.go](file://internal/app/rate_limit_failure.go) | go · 62 | `UpstreamRateLimitSignal` [rate_limit_failure.go L23](file://internal/app/rate_limit_failure.go#L23)、`RateLimitCooldownFromFailure` [rate_limit_failure.go L42](file://internal/app/rate_limit_failure.go#L42) |
| [rate_limit_failure_test.go](file://internal/app/rate_limit_failure_test.go)（测试） | go · 67 | `TestUpstreamRateLimitSignalTraeText` [rate_limit_failure_test.go L8](file://internal/app/rate_limit_failure_test.go#L8)、`TestUpstreamRateLimitSignalIgnoresQuota` [rate_limit_failure_test.go L21](file://internal/app/rate_limit_failure_test.go#L21)、`TestNormalizeRateLimitCode3004` [rate_limit_failure_test.go L34](file://internal/app/rate_limit_failure_test.go#L34)、`TestRateLimitCooldownFromFailureMarksKey` [rate_limit_failure_test.go L40](file://internal/app/rate_limit_failure_test.go#L40) |


**章节来源** [quality_fields.go L1](file://internal/app/quality_fields.go#L1)、[quota.go L1](file://internal/app/quota.go#L1)、[quota_cooldown_stamp.go L1](file://internal/app/quota_cooldown_stamp.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["QualityFeatureDriven · quality_fields.go L53"]
 N2["QualityFeatureDrivenColumns · quality_fields.go L43"]
 N1 -->|L54| N2
 N3["isLongRateLimit · quota.go L71"]
 N4["quotaBodyMatch · quota.go L135"]
 N3 -->|L77| N4
 N5["QuotaCodes · quota.go L83"]
 N6["strOf · tiers.go L153"]
 N5 -->|L84| N6
 N7["QuotaExhausted · quota.go L124"]
 N7 -->|L125| N5
 N8["truncateBytes · failover.go L953"]
 N4 -->|L139| N8
 N9["QuotaResetHour · quota.go L153"]
 N10["intOf · tiers.go L132"]
 N9 -->|L154| N10
 N11["QuotaResetAt · quota.go L164"]
 N12["Now · app.go L110"]
 N11 -->|L165| N12
 N13["QuotaResetAtFrom · quota.go L171"]
 N13 -->|L175| N9
```

**图表来源** [quality_fields.go L54](file://internal/app/quality_fields.go#L54)、[quota.go L77](file://internal/app/quota.go#L77)、[quota.go L84](file://internal/app/quota.go#L84)、[quota.go L125](file://internal/app/quota.go#L125)、[quota.go L139](file://internal/app/quota.go#L139)、[quota.go L154](file://internal/app/quota.go#L154)、[quota.go L165](file://internal/app/quota.go#L165)、[quota.go L175](file://internal/app/quota.go#L175)


**章节来源** [quality_fields.go L54](file://internal/app/quality_fields.go#L54)、[quota.go L77](file://internal/app/quota.go#L77)

## 详细分析

从本组文件可追踪到 23 个其他分组，另有 46 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `QuotaCooldownFromFailure` 到 `SetEX`

1. `QuotaCooldownFromFailure` [quota_failure.go L34](file://internal/app/quota_failure.go#L34)。接收者 `*App`。签名 `func(src, sk map[string]any, text string) int`。调用见 `sec := a.QuotaCooldownMark(src, keyID)`。局部判断 `a == nil || sk == nil || text == ""` [quota_failure.go L35](file://internal/app/quota_failure.go#L35)，成立时执行 `return 0` [quota_failure.go L36](file://internal/app/quota_failure.go#L36)。
2. `QuotaCooldownMark` [quota.go L207](file://internal/app/quota.go#L207)。接收者 `*App`。签名 `func(src map[string]any, keyID int) int`。调用位于 `keyID > 0` 成立的分支 [quota.go L213](file://internal/app/quota.go#L213)。调用见 `a.QuotaCooldownMarkStamp(keyID, sec)`。局部判断 `!a.RouteCooldownEnabled()` [quota.go L209](file://internal/app/quota.go#L209)，成立时执行 `return 0` [quota.go L210](file://internal/app/quota.go#L210)。
3. `QuotaCooldownMarkStamp` [quota_cooldown_stamp.go L49](file://internal/app/quota_cooldown_stamp.go#L49)。接收者 `*App`。签名 `func(keyID, sec int)`。调用见 `a.Redis.SetEX(quotaCooldownStampKey(keyID), sec, Itoa(int(a.Now().Unix())))`。局部判断 `keyID <= 0 || a.Redis == nil` [quota_cooldown_stamp.go L50](file://internal/app/quota_cooldown_stamp.go#L50)，成立时执行 `return` [quota_cooldown_stamp.go L51](file://internal/app/quota_cooldown_stamp.go#L51)。
4. `SetEX` [redis.go L230](file://internal/redisclient/redis.go#L230)。目标定义位于本组之外。
- **变更影响** 若调整 `SetEX`，还需检查 `LongRateLimitMark` 在 [quota.go L252](file://internal/app/quota.go#L252) 的调用。

```mermaid
flowchart TD
 F0["QuotaCooldownFromFailure · quota_failure.go L34"]
 F0 -->|调用 L53| F1["QuotaCooldownMark · quota.go L207"]
 F1 -->|调用 L218| F2["QuotaCooldownMarkStamp · quota_cooldown_stamp.go L49"]
 F2 -->|调用 L56| F3["SetEX · redis.go L230"]
```

**图表来源** [quota_failure.go L53](file://internal/app/quota_failure.go#L53)、[quota.go L218](file://internal/app/quota.go#L218)、[quota_cooldown_stamp.go L56](file://internal/app/quota_cooldown_stamp.go#L56)

- E1 · `QualityFeatureDriven` 在 [quality_fields.go L54](file://internal/app/quality_fields.go#L54) 调用 `QualityFeatureDrivenColumns`，目标定义见 [quality_fields.go L43](file://internal/app/quality_fields.go#L43)。
- E2 · `isLongRateLimit` 在 [quota.go L77](file://internal/app/quota.go#L77) 调用 `quotaBodyMatch`，目标定义见 [quota.go L135](file://internal/app/quota.go#L135)。
- E3 · `QuotaCodes` 在 [quota.go L84](file://internal/app/quota.go#L84) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E4 · `QuotaExhausted` 在 [quota.go L125](file://internal/app/quota.go#L125) 调用 `QuotaCodes`，目标定义见 [quota.go L83](file://internal/app/quota.go#L83)。
- E5 · `quotaBodyMatch` 在 [quota.go L139](file://internal/app/quota.go#L139) 调用 `truncateBytes`，目标定义见 [failover.go L953](file://internal/app/failover.go#L953)。
- E6 · `QuotaResetHour` 在 [quota.go L154](file://internal/app/quota.go#L154) 调用 `intOf`，目标定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。
- E7 · `QuotaResetAt` 在 [quota.go L165](file://internal/app/quota.go#L165) 调用 `Now`，目标定义见 [app.go L110](file://internal/app/app.go#L110)。
- E8 · `QuotaResetAtFrom` 在 [quota.go L175](file://internal/app/quota.go#L175) 调用 `QuotaResetHour`，目标定义见 [quota.go L153](file://internal/app/quota.go#L153)。
- E9 · `QuotaCooldownSeconds` 在 [quota.go L187](file://internal/app/quota.go#L187) 调用 `QuotaCooldownUsesReset`，目标定义见 [cooldown_sec.go L100](file://internal/app/cooldown_sec.go#L100)。
- E10 · `QuotaCooldownMark` 在 [quota.go L209](file://internal/app/quota.go#L209) 调用 `RouteCooldownEnabled`，目标定义见 [cooldown.go L29](file://internal/app/cooldown.go#L29)。
- E11 · `LongRateLimitMark` 在 [quota.go L240](file://internal/app/quota.go#L240) 调用 `QuotaCooldownSeconds`，目标定义见 [quota.go L186](file://internal/app/quota.go#L186)。
- E12 · `QuotaCooldownActive` 在 [quota.go L281](file://internal/app/quota.go#L281) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `QualityFeatureDriven` 在 [quality_fields.go L55](file://internal/app/quality_fields.go#L55) 判断 `c == col`。该分支执行 `return true`，见 [quality_fields.go L56](file://internal/app/quality_fields.go#L56)。
- `isLongRateLimit` 在 [quota.go L73](file://internal/app/quota.go#L73) 判断 `retryAfter > LongRateLimitMinSeconds`。该分支执行 `return true`，见 [quota.go L74](file://internal/app/quota.go#L74)。
- `QuotaCooldownMarkStamp` 在 [quota_cooldown_stamp.go L50](file://internal/app/quota_cooldown_stamp.go#L50) 判断 `keyID <= 0 || a.Redis == nil`。该分支执行 `return`，见 [quota_cooldown_stamp.go L51](file://internal/app/quota_cooldown_stamp.go#L51)。
- `RelayCreditsStillAvailable` 在 [quota_credit_recheck.go L16](file://internal/app/quota_credit_recheck.go#L16) 判断 `a == nil || src == nil || sk == nil`。该分支执行 `return false`，见 [quota_credit_recheck.go L17](file://internal/app/quota_credit_recheck.go#L17)。
- `QuotaCooldownFromFailure` 在 [quota_failure.go L35](file://internal/app/quota_failure.go#L35) 判断 `a == nil || sk == nil || text == ""`。该分支执行 `return 0`，见 [quota_failure.go L36](file://internal/app/quota_failure.go#L36)。
- `QuotaStatusOf` 在 [quota_status.go L21](file://internal/app/quota_status.go#L21) 判断 `raw == ""`。该分支执行 `return ""`，见 [quota_status.go L22](file://internal/app/quota_status.go#L22)。
- `qwenBareTokenOK` 在 [qwencode.go L71](file://internal/app/qwencode.go#L71) 判断 `len(s) < 16 || len(s) > 4096`。该分支执行 `return false`，见 [qwencode.go L72](file://internal/app/qwencode.go#L72)。
- `UpstreamRateLimitSignal` 在 [rate_limit_failure.go L33](file://internal/app/rate_limit_failure.go#L33) 判断 `strings.Contains(low, kw)`。该分支执行 `return true`，见 [rate_limit_failure.go L34](file://internal/app/rate_limit_failure.go#L34)。
- `QuotaCodes` 在 [quota.go L85](file://internal/app/quota.go#L85) 判断 `raw == ""`。该分支执行 `return defaultQuotaCodes()`，见 [quota.go L86](file://internal/app/quota.go#L86)。
- `QuotaCooldownMarkedAt` 在 [quota_cooldown_stamp.go L64](file://internal/app/quota_cooldown_stamp.go#L64) 判断 `keyID <= 0 || a.Redis == nil`。该分支执行 `return 0`，见 [quota_cooldown_stamp.go L65](file://internal/app/quota_cooldown_stamp.go#L65)。
- `RelayCreditsStillAvailable` 在 [quota_credit_recheck.go L20](file://internal/app/quota_credit_recheck.go#L20) 判断 `!RelayAccountSupported(protocol)`。该分支执行 `return false`，见 [quota_credit_recheck.go L21](file://internal/app/quota_credit_recheck.go#L21)。
- `QuotaCooldownFromFailure` 在 [quota_failure.go L38](file://internal/app/quota_failure.go#L38) 判断 `!quotaBodyMatch(QuotaKeywords(src), []byte(text))`。该分支执行 `return 0`，见 [quota_failure.go L39](file://internal/app/quota_failure.go#L39)。


**章节来源** [quota_failure.go L34](file://internal/app/quota_failure.go#L34)、[quota.go L207](file://internal/app/quota.go#L207)、[quota_cooldown_stamp.go L49](file://internal/app/quota_cooldown_stamp.go#L49)

## 依赖分析

实际读到 13 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `context` — [quota_cooldown_stamp_test.go](file://internal/app/quota_cooldown_stamp_test.go)
- `crypto/sha1` — [qwencode.go](file://internal/app/qwencode.go)
- `crypto/sha256` — [qwencode.go](file://internal/app/qwencode.go)
- `encoding/base64` — [qwencode.go](file://internal/app/qwencode.go)
- `encoding/hex` — [qwencode.go](file://internal/app/qwencode.go)
- `encoding/json` — [qwencode.go](file://internal/app/qwencode.go)
- `fmt` — [qwencode.go](file://internal/app/qwencode.go)
- `log` — [quota_cooldown_stamp.go](file://internal/app/quota_cooldown_stamp.go)
- `net/url` — [qwencode.go](file://internal/app/qwencode.go)
- `strconv` — [quota_status.go](file://internal/app/quota_status.go)
- `strings` — [quota.go](file://internal/app/quota.go)
- `testing` — [quota_cooldown_stamp_test.go](file://internal/app/quota_cooldown_stamp_test.go)

### 来自其他分组的调用

- I1 · `TestQuotaKeywordCoversWorkBuddy` 在 [contextcooldown_test.go L209](file://internal/app/contextcooldown_test.go#L209) 调用 `QuotaKeywords`，目标定义见 [quota.go L104](file://internal/app/quota.go#L104)。
- I2 · `TestQuotaKeywordCoversWorkBuddy` 在 [contextcooldown_test.go L209](file://internal/app/contextcooldown_test.go#L209) 调用 `quotaBodyMatch`，目标定义见 [quota.go L135](file://internal/app/quota.go#L135)。
- I3 · `keyRecoveryRemaining` 在 [cooldown_auth_scope.go L116](file://internal/app/cooldown_auth_scope.go#L116) 调用 `QuotaCooldownRemaining`，目标定义见 [quota.go L289](file://internal/app/quota.go#L289)。
- I4 · `TestQuotaCooldownForAccountNil` 在 [cooldown_auth_scope_test.go L96](file://internal/app/cooldown_auth_scope_test.go#L96) 调用 `quotaCooldownForAccount`，目标定义见 [quota_cooldown_stamp.go L115](file://internal/app/quota_cooldown_stamp.go#L115)。
- I5 · `CredentialError` 在 [credential_check.go L62](file://internal/app/credential_check.go#L62) 调用 `QwenParseCredential`，目标定义见 [qwencode.go L86](file://internal/app/qwencode.go#L86)。
- I6 · `classifyFailure` 在 [failover_attempt.go L89](file://internal/app/failover_attempt.go#L89) 调用 `QuotaExhausted`，目标定义见 [quota.go L124](file://internal/app/quota.go#L124)。


**章节来源** [quota_cooldown_stamp_test.go](file://internal/app/quota_cooldown_stamp_test.go)、[qwencode.go](file://internal/app/qwencode.go)、[quota_cooldown_stamp.go](file://internal/app/quota_cooldown_stamp.go)

## 性能考虑

在本范围发出的调用边中，`strOf` 被指向 25 次，定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L153](file://internal/app/tiers.go#L153)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [quality_fields.go](file://internal/app/quality_fields.go)、[quota.go](file://internal/app/quota.go)、[quota_cooldown_stamp.go](file://internal/app/quota_cooldown_stamp.go)
