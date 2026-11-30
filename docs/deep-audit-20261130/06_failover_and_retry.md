# 06 · 故障转移、重试与负载均衡

> 采集时间：2026-11-30 17:35 (Asia/Shanghai)
> **本阶段只读采集**

---

## 1. 完整调用树

```
ProxyWithFailover                    failover_part2.go:13
  │
  ├─ SourceKeysEnabled(src.id)       取本源所有启用密钥
  ├─ buildBindCtx()                  会话粘性/密钥独占上下文
  ├─ retryDeadlineFor()              本次请求的重试截止时间
  ├─ SessionBindGet()                是否已锁定某把密钥
  │
  └─ fallbackChain                   failover_part2.go:177
       │
       ├─[① 主源] trySource         failover_part3.go:10
       │     │
       │     ├─ trySourceKeys        failover_part4.go:16
       │     │     └─ runOneRound    failover_part4.go:106
       │     │          ├─ prepareKeyCandidates   洗牌/粘性锁定/跳过判定
       │     │          └─ attempt                 failover_part5.go:49
       │     │               ├─ RateHitSource()
       │     │               ├─ BuildRequest()     ★ 协议转换
       │     │               ├─ ForwardOnceCtx()   ★ 真实 HTTP
       │     │               └─ (400 时) retryWithSuggestedForm / retryWithDegradedBody
       │     │
       │     └─[同源换模型] (仅 auto) sourceOtherModels → trySourceKeys
       │
       ├─[② 备源] tryBackups        failover_part3.go:57
       │     ├─ SourceCandidates(clientModel, tried, ctx)
       │     ├─ backupBody["model"] = SourceMapModel(next, clientModel)   ★ 重映射
       │     └─ trySource(next, backupBody, ...)
       │
       └─ buildAllFailedResult()     failover_part2.go:76
```

**状态：已由源码确认**

---

## 2. 重试与上限常量

`internal/app/failover.go:18-32`：

```go
const (
	// 单 Key 连续失败上限：超过自动跳过
	SourceKeyMaxFail = 3

	// 429 首轮快速重试间隔（秒）
	SourceKeyRetryFirstWait = 2
	// 429 持续时的探测间隔（秒）
	SourceKeyRetryProbeWait = 4
	// 429 挂起总预算（秒），必须小于外层 V1WaitMaxTotal
	SourceKeyRetryMax = 55

	// 多备源遍历上限默认值（settings.failover_max_sources 可覆盖）
	defaultFailoverMaxSources = 3
)
```

| 维度 | 上限 |
|---|---|
| 单密钥连续失败 | 3 次后跳过 |
| 429 挂起总预算 | 55 秒 |
| 备源遍历 | 3 个（可配置） |
| 上游 HTTP 总超时 | 180 秒（`upstream_part3.go:79`） |
| 流式停滞检测 | 60 秒（`upstream_part3.go:126`） |

**状态：已由源码确认**

---

## 3. 故障转移条件

`failover_part5.go:14-38`：

```go
// isClientFaultCode 该状态码是否属于「客户端请求本身有问题」
func isClientFaultCode(code int) bool {
	switch code {
	case 400, 413, 422:
		return true
	}
	return false
}

// isUpstreamNonClientError 是否属于「上游侧临时问题」，应当换密钥重试
func isUpstreamNonClientError(code int) bool {
	if code == 0 {
		return true // 网络错误/无响应
	}
	if isClientFaultCode(code) {
		return false
	}
	if code == 401 || code == 403 || code == 404 {
		return true
	}
	return code >= 500
}
```

| 上游状态 | 是否换密钥 | 是否换源 | 是否冷却源 |
|---|---|---|---|
| 200-299 | — | — | 清除冷却 |
| 400 / 413 / 422 | ❌ | ❌ | ❌ |
| 401 / 403 / 404 | ✅ | ✅ | 视情况 |
| 429 | ✅ | ✅ | 是 |
| 5xx | ✅ | ✅ | 是 |
| 0（网络） | ✅ | ✅ | ❌ |

**状态：已由源码确认**

---

## 4. 400 的两级自动修复重试

`failover_degrade.go` 定义了收到 400 后的两条修复路径：

### 4.1 `retryWithSuggestedForm`（形态转换，优先）

```go
func (a *App) retryWithSuggestedForm(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, at *AttemptResult, clientModel string, stream bool) *AttemptResult {

	if at.OK || at.HTTP != 400 {
		return at
	}
	form := suggestFormFromError(string(at.Body))
	if form == "" {
		return at
	}
	converted := ConvertBodyToForm(body, form)
	if converted == nil {
		return at
	}
	if retry := a.attempt(ctx, src, sk, keyPlain, converted, stream); retry.OK || retry.HTTP != 400 {
		a.recordSuggestedForm(intOf(src, "id"), clientModel, form)
		return retry
	}
	return at
}
```

### 4.2 `retryWithDegradedBody`（逐级剥离，兜底）

```go
// 三级降级，每级只在上一次仍 400 时才继续：
//  1. 清洗 messages（去 reasoning_content / 空 assistant）
//  2. 再剥离非标准顶层字段（preserve_thinking 等）
//  3. 最后才放弃（交给客户端）
func (a *App) retryWithDegradedBody(...) *AttemptResult {
	if at.OK || at.HTTP != 400 || !upstreamInvalidParam(string(at.Body)) {
		return at
	}
	// ① 清洗消息
	if cleanBody := sanitizeChatMessages(body); cleanBody != nil {
		if retry := a.attempt(ctx, src, sk, keyPlain, cleanBody, stream); retry.OK || retry.HTTP != 400 {
			at = retry
		}
	}
	// ② 仍 400：剥离非标准字段
	if !at.OK && at.HTTP == 400 {
		if stripped, removed := StripUnsupportedFields(body); stripped != nil {
			if retry := a.attempt(ctx, src, sk, keyPlain, stripped, stream); retry.OK || retry.HTTP != 400 {
				at = retry
				a.markUnsupportedFields(intOf(src, "id"), removed)
			}
		}
	}
	return at
}
```

**状态：已由源码确认**

### 4.3 ⚠️ 这意味着一次用户请求最多可能打上游 5+ 次

| 次数 | 场景 |
|---|---|
| 1 | 原始请求 |
| 2 | `retryWithSuggestedForm` |
| 3 | `retryWithDegradedBody` ① 清洗 |
| 4 | `retryWithDegradedBody` ② 剥离 |
| 5+ | 换密钥 × 3 / 换备源 × 3 |

**推测，尚未验证**：如果前几次请求已经**被上游实际执行**（只是返回 400），
可能导致**重复执行**。但由于 400 意味着请求未被接受，风险较低。

**真正的高风险场景**：429 挂起重试（`suspendAndRetry`）——若上游已开始处理但返回 429，
重试可能导致重复。**这需要第二阶段验证。**

---

## 5. 请求体是否重新构造

**结论：每次 `attempt` 都重新调用 `BuildRequest`。**

`failover_part5.go:62`：

```go
up, err := a.BuildRequest(src, keyPlain, body, stream)
if err != nil {
	return &AttemptResult{Error: err.Error()}
}
sentAt := time.Now()
res := a.ForwardOnceCtx(ctx, src, up, stream)
```

**状态：已由源码确认**

**但注意**：`body` 是**传入的引用**，`BuildRequest` 内部：
- `openai` 分支：`payload := a.UpstreamNormalizeOpenAIBody(body)` → `copyMap` 浅拷贝
- **`UpstreamNormalizeOpenAIBody` 会原地 `delete(mm, "reasoning_content")`**

所以：**第一次 `attempt` 后，原 `body` 里的 `reasoning_content` 已被删除**，
后续重试无法恢复。这是**不可逆的副作用**。

**状态：已由源码确认**

---

## 6. 请求参数是否改变

| 环节 | 是否改变 `body` | 说明 |
|---|---|---|
| `chatPrepare` 阶段 | ✅ 改（模型名、max_tokens、messages） | 切源**之前** |
| `tryBackups` | ✅ 只改 `model` | `backupBody["model"] = SourceMapModel(next, clientModel)` |
| `trySource` 同源换模型 | ✅ 改 `model` | `altBody["model"] = SourceMapModel(src, alt)` |
| `retryWithSuggestedForm` | ✅ 改思考形态 | `ConvertBodyToForm` |
| `retryWithDegradedBody` | ✅ 删字段 | `sanitizeChatMessages` / `StripUnsupportedFields` |
| `BuildRequest` | ⚠️ **原地删 `reasoning_content`** | 不可逆 |

**状态：已由源码确认**

---

## 7. 【关键风险】切源后上下文预算不重算

### 7.1 事实

预算在 `chatPrepare` 阶段（`chat_prepare.go:44`）**一次性算好**：

```go
upBody, bag, qmeta, ok := s.chatPrepare(w, r, body, src, model, c, isResponses)
res := s.chatForward(w, r, src, upBody, stream, model, c, tier, isAuto, bag)
```

进入 `chatForward` → `ProxyWithFailover` 后，切源只做：

```go
backupBody := copyMap(body)
backupBody["model"] = SourceMapModel(next, clientModel)
```

**不会重新调用 `CtxApply` / `ClampMaxOutput`。**

**状态：已由源码确认**

### 7.2 风险场景（推测，尚未验证）

| 场景 | 主源 A | 备源 B | 实际后果 |
|---|---|---|---|
| 窗口差异 | `context_window = 1,000,000` | `200,000` | 按 A 算的预算（约 90 万）发给 B |
| 输出上限差异 | `max_output_tokens = 50,000` | NULL（兜底 8192） | `max_tokens` 未按 B 收紧 |
| 协议差异 | openai | workbuddy | 同一 `body` 用不同协议构造 |

**从生产数据看，这种差异是真实存在的**（见 03 文档 3.3 节）：

| 源 | 真名 | context_window |
|---|---|---|
| 79 WorkBuddy | deepseek-v4-flash | 1,000,000 |
| 11 openruter | openrouter/free | 200,000 |

**相差 5 倍。**

### 7.3 这会怎样表现？

1. 用户请求 `deepseek-flash`
2. 主源 79 失败（如 429）
3. 切到备源 11（窗口 20 万）
4. 但预算按 79 的 100 万算的，请求体里是 50 万 token
5. 源 11 上游**静默截断**或 400

**用户感知**：这次回答突然变差/失忆，但客户端显示 200。

**这直接对应您提的场景 C 和 D。**

**状态：推测，尚未验证（需第二阶段构造真实场景）**

---

## 8. 是否可能重复执行工具调用

### 8.1 流式场景

`failover.go:80-81` 有 `Streamed bool` 字段（「是否已向客户端输出过内容」）。
一旦已输出，不应再重试（避免客户端收到两段回复）。

### 8.2 非流式场景

工具调用是**模型输出**，不是网关执行。网关只转发。
所以「重复执行工具调用」的前提是：**客户端收到两次响应**。

网关的保证：
- 非流式：`chatWriteOnce` 只写一次
- 流式：`Streamed` 短路

**状态：已由源码确认（部分）**

### 8.3 ⚠️ 但有一个风险点

若上游**已实际处理请求**（产生了计费/副作用）但返回 429，
网关会重试 → 上游再处理一次 → **用户被计费两次**。

**状态：推测，尚未验证**

---

## 9. 负载均衡策略

### 9.1 选源

| 模式 | 函数 | 策略 |
|---|---|---|
| `auto` | `PickRandomSource` | 随机 |
| `family` | `SelectFamilyModel` + `PickSource` | 按档位（额度档优先，否则最小档） |
| 裸名 | `ResolveRequest` + `PickSource` | 同上 |
| 档位前缀 | `PickSource` + `TierHint` | 硬约束该档位 |

### 9.2 源内密钥选择

`prepareKeyCandidates`（`failover_keys.go`）：
- 随机起始（避免总是打第一个 key）
- 会话粘性时锁定绑定 key
- 跳过冷却/额度耗尽/积分用完的 key

**状态：已由源码确认**

---

## 10. 小结：故障转移层可能导致「降智」的原因

| # | 原因 | 证据强度 | 场景 |
|---|---|---|---|
| 1 | **切源后预算不重算** | 已由源码确认（是缺陷）；影响推测 | C / D |
| 2 | 切源后 `max_tokens` 不按新源收紧 | 已由源码确认 | C |
| 3 | `reasoning_content` 首次 attempt 后不可恢复 | 已由源码确认 | B |
| 4 | 同别名跨源模型差异巨大（5.2 倍窗口） | 已由生产数据确认 | A |
| 5 | 单次请求最多打上游 5+ 次 | 已由源码确认 | 成本/重复 |
| 6 | 429 重试可能导致重复计费 | 推测，尚未验证 | 成本 |

**#1 和 #2 是最值得外部审查重点关注的。**
