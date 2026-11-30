# 02 · 完整请求生命周期与上下文处理

> 采集时间：2026-11-30 17:15 (Asia/Shanghai)
> 起点：`internal/httpsrv/chat.go:22 handleChat`
> 终点：`internal/app/upstream_part3.go:68 ForwardOnceCtx` → 响应处理
> **本阶段只读采集**

---

## 0. 调用链总览（按执行顺序）

```
HTTP POST /v1/chat/completions
  │
  ├─[S0] v1Auth（鉴权，未在本次任务范围但影响 c 对象）
  │
  ├─[S1] chatPreflight                internal/httpsrv/chat_preflight.go:16
  │        ├─ decodeJSONBody           → body map[string]any
  │        ├─ 日限额 / RPM / 余额门     → 可能 429/402/403
  │        ├─ ResponsesToChatRequest   → 仅 isResponses 时
  │        └─ ValidateMessages         → 可能 400
  │
  ├─[S2] chatSelectSource             internal/httpsrv/chat_select.go:18
  │        ├─ SplitModelPrefix         → bare, tier
  │        ├─ SelectFamilyModel        → src, matched(★别名), ...
  │        ├─ PickSource / PickRandomSource
  │        └─ body["model"] = matched  ★ 改写 body
  │
  ├─[S3] chatPrepare                  internal/httpsrv/chat_prepare.go:18
  │        ├─ chatValidateRequest
  │        │    ├─ ProtocolValidate          （只读）
  │        │    └─ ParamGuardRejectReason    （只读，可能 400）
  │        ├─ PrepareUpstreamRequestEx       ★ 大改造
  │        ├─ ClampMaxOutput                 ★ 可能改写 max_tokens
  │        ├─ chatApplyContextBudget         ★ 可能删消息 / 400
  │        └─ chatFillDiagnostics            （只写诊断袋）
  │
  ├─[S4] chatForward                  internal/httpsrv/chat.go:71
  │        └─ ProxyWithFailover        internal/app/failover_part2.go:13
  │             └─ fallbackChain → trySource → attempt
  │                  ├─ BuildRequest    ★ 协议转换
  │                  └─ ForwardOnceCtx  ★ 真实 HTTP
  │
  └─[S5] 输出
           ├─ chatWriteFailure  internal/httpsrv/chat_write.go:26
           ├─ chatWriteStream   :63
           └─ chatWriteOnce     :111
```

**状态：已由源码确认**

---

## 1. 逐环节数据变换表

### S0 鉴权（前置，不在本任务追踪范围）

输出：`*app.Client`（含 `Key` 密钥行、`KeyType`、`UserID`、`EffectiveTierMask`）

---

### S1 chatPreflight —— 读体与前置校验

**源码**：`internal/httpsrv/chat_preflight.go:16-71`（全文见下）

```go
func (s *Server) chatPreflight(w http.ResponseWriter, r *http.Request, c *app.Client, isResponses bool) (map[string]any, bool) {
	body, err := decodeJSONBody(r)
	if err != nil {
		clientAPIError(w, "请求体必须是合法的 JSON", 400, "invalid_request_error")
		return nil, false
	}

	// 客户端日限额
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		clientAPIError(w, "已达今日请求上限", 429, "rate_limit_exceeded")
		return nil, false
	}
	if daily > 0 {
		s.App.RateHit("client:"+itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
	}

	// 每分钟限速
	if sec := s.App.RPMExceeded(c, app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)); sec > 0 {
		clientAPIError(w, rpmRejectMessage(s.App, c, sec), 429, "rpm_limit_exceeded")
		return nil, false
	}

	// 余额拦截门
	if gate := s.App.BillingGate(c); gate != nil {
		clientAPIError(w, gate.Message, gate.Code, gate.Type)
		return nil, false
	}

	// Responses 协议：input/instructions → messages
	if isResponses {
		body = app.ResponsesToChatRequest(body)
	}

	// 消息校验
	if msg, code, typ := app.ValidateMessages(body); code != 0 {
		clientAPIError(w, msg, code, typ)
		return nil, false
	}
	return body, true
}
```

| 检查项 | 输入 | 输出 | 改模型名 | 改消息 | 删消息 | 改顺序 | 转字段 | 丢多模态 | 改参数 |
|---|---|---|---|---|---|---|---|---|---|
| 读体 | HTTP body | `map[string]any` | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| 日限额/RPM/余额 | `c` | — | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| `ResponsesToChatRequest` | Responses 形状 | Chat 形状 | 否 | **是** | 否 | 否 | **是** | **待查（见 05）** | 否 |
| `ValidateMessages` | body | 可能注入 system | 否 | **是** | 否 | 否 | 否 | 否 | 否 |

**⚠️ 注意**：`ValidateMessages` 在「空 messages 但有 tools」时会**自动注入一条 system**。
这是网关主动添加客户端没发的内容（状态：已由源码注释确认）。

---

### S2 chatSelectSource —— 选源与模型名改写

**源码**：`internal/httpsrv/chat_select.go:18-61`

关键代码：

```go
func (s *Server) chatSelectSource(w http.ResponseWriter, r *http.Request, body map[string]any, c *app.Client) (map[string]any, string, bool) {
	rawModel, _ := body["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	if isAuto {
		picked, m, ok := s.chatSelectAuto(w, c)
		if !ok { return nil, "", false }
		body["model"] = m          // ★ 改写 body["model"]
		return picked, m, true
	}

	// family 模式下裸名/族前缀走源推导
	if tier == nil && s.App.NamingMode() == "family" {
		picked, matched, code, errStr := s.App.SelectFamilyModel(bare, c.KeyType, c.UserID, &c.EffectiveTierMask, c.ExtraOnlyTierMask())
		if code != 0 {
			typ, msg := splitTypMsg(errStr)
			clientAPIError(w, msg, code, typ)
			return nil, "", false
		}
		body["model"] = matched     // ★ matched 是**别名**
		return picked, matched, true
	}
	...
}
```

| 项目 | 结果 |
|---|---|
| 输入 | `body`（含客户端原始 `model`） |
| 输出 | `(src, model, ok)`，**同时原地改写 `body["model"]`** |
| 改模型名 | **是** —— `body["model"] = matched` |
| 改消息 | 否 |
| 删消息 | 否 |
| 改顺序 | 否 |
| 转字段 | 否 |
| 丢多模态 | 否 |
| 改参数 | 否 |

**关键事实（状态：已由源码确认）**：

`SelectFamilyModel` 返回的 `matched` 是**源内模型名或别名**，取决于请求名。
`internal/app/resolve_part2.go:143-157`：

```go
src := a.PickSource(matched, ctx)
...
if src == nil {
	return nil, "", 503, "no_source_available|模型 \"" + matched + "\" 没有可用的 API 源（不存在、已禁用或已限流）"
}
return src, matched, 0, ""
```

其中 `matched` 来自 `SourceSupports(src, cand)` 的候选匹配（`cand` 是客户端请求的裸名）。
所以**如果客户端请求别名，matched 就是别名**。

---

### S3 chatPrepare —— 预处理（改动最集中的环节）

**源码**：`internal/httpsrv/chat_prepare.go:18-65`

```go
func (s *Server) chatPrepare(w http.ResponseWriter, r *http.Request, body map[string]any, src map[string]any, model string, c *app.Client, isResponses bool) (map[string]any, *app.QualityBag, qualityMeta, bool) {
	bag := s.App.NewQualityBag()

	// 模块 C + D：协议结构校验与参数分级拒绝
	if !s.chatValidateRequest(w, body, src, model, bag) {
		return nil, nil, qualityMeta{}, false
	}

	// 请求预处理
	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(body, src, model, c)
	if thinkReject != "" {
		clientAPIError(w, thinkReject, 400, "thinking_not_supported")
		return nil, nil, qualityMeta{}, false
	}

	// 输出上限封顶（必须在上下文预算之前）
	if limit, from := s.App.ClampMaxOutput(upBody, src, model); limit > 0 {
		bag.Set(map[string]any{"max_output_clamped": limit, "max_output_source": from})
	}

	// 上下文预算（模块 A）
	var trimApplied bool
	var trimmedCount int
	var budgetOK bool
	upBody, trimApplied, trimmedCount, budgetOK = s.chatApplyContextBudget(w, upBody, src, model, c)
	if !budgetOK {
		return nil, nil, qualityMeta{}, false
	}

	s.chatFillDiagnostics(bag, body, upBody, src, model, c, isResponses)
	qmeta := buildQualityMeta(upBody, trimApplied, trimmedCount)
	return upBody, bag, qmeta, true
}
```

#### S3.1 PrepareUpstreamRequestEx —— 最大改造点

**源码**：`internal/app/prepare_part3.go:13-113`（全文已采集，见下）

逐步变换：

| 步骤 | 代码行 | 操作 | 改模型名 | 改消息 | 删消息 | 改顺序 | 转字段 | 丢多模态 | 改参数 |
|---|---|---|---|---|---|---|---|---|---|
| 1) 模型映射 | :17 | `out["model"] = SourceMapModel(src, model)` | **是（别名→真名→model_map）** | 否 | 否 | 否 | 否 | 否 | 否 |
| 2) 字段适配 | :27 | `AdaptFields` | 否 | 否 | 否 | 否 | **是** | 否 | **是** |
| 3) tools 归一 | :54-60 | null/空 → 删键 | 否 | 否 | 否 | 否 | 否 | 否 | **是（删 tools 键）** |
| 4) reasoning_effort | :64-85 | 归一/删除 | 否 | 否 | 否 | 否 | **是** | 否 | **是** |
| 5) 输出上限 | :88 | `CapMaxOutputTokens` | 否 | 否 | 否 | 否 | 否 | 否 | **是（>65536 截断）** |
| 6) thinking | :106-110 | 注入或清除 | 否 | 否 | 否 | 否 | **是** | 否 | **是** |

**⚠️ 发现（状态：已由源码确认，候选缺陷）**：

第 156 行 `effectiveThinkingMode` 用 **`ModelMetaAll()[sid][model]` 直接按别名查**：

```go
func (a *App) effectiveThinkingMode(src map[string]any, model string) int {
	// 模型级：model_meta.thinking_mode
	if mm := a.ModelMetaAll()[intOf(src, "id")][model]; mm != nil {
		if mm.ThinkingMode == ThinkingModeOn || mm.ThinkingMode == ThinkingModeOff {
			return mm.ThinkingMode
		}
	}
	...
}
```

这**与已修复的 `ModelCapInt` 是同一类错位**：若 `model` 是别名，
`model_meta.thinking_mode` 读不到，回退到源级/自动。

**同类错位还有一处**：`internal/app/relay_effort_normalize.go:63`

```go
func (a *App) effortJSONCapability(sourceID int, model string) (ThinkCapability, bool) {
	mm := a.ModelMetaAll()[sourceID][model]
	if mm == nil || strings.TrimSpace(mm.EffortJSON) == "" {
		return ThinkCapability{}, false
	}
	...
}
```

**影响（推测，尚未验证）**：别名请求的 `thinking_mode` / `effort_json` 配置失效，
可能导致「明明配了不注入思考，实际注入了」或「档位归一失效」。

#### S3.2 ClampMaxOutput

**源码**：`internal/app/maxoutput_clamp.go:100-127`

```go
func (a *App) ClampMaxOutput(body map[string]any, src map[string]any, model string) (int, string) {
	if body == nil { return 0, "" }
	limit, from := a.MaxOutputLimit(src, model)
	if limit <= 0 { return 0, "" }
	changed := false
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		v, ok := body[f]
		if !ok || v == nil { continue }
		n, ok := toIntStrict(v)
		if !ok || n <= 0 { continue }
		if n > limit {
			body[f] = limit        // ★ 静默缩减
			changed = true
		}
	}
	if !changed { return 0, "" }
	return limit, from
}
```

| 项目 | 结果 |
|---|---|
| 改模型名 | 否 |
| 改消息 | 否 |
| 改参数 | **是：max_tokens / max_completion_tokens / max_output_tokens 三字段之一超过上游上限时被静默改为上限值** |

#### S3.3 chatApplyContextBudget

**源码**：`internal/httpsrv/chat_prepare.go:140-156`

```go
func (s *Server) chatApplyContextBudget(w http.ResponseWriter, upBody map[string]any, src map[string]any, model string, c *app.Client) (map[string]any, bool, int, bool) {
	var key map[string]any
	if c != nil { key = c.Key }
	ctxRes := s.App.CtxApply(upBody, src, model, key)
	if ctxRes.Reject != "" {
		clientAPIError(w, ctxRes.Reject, 400, "context_budget_exceeded")
		return nil, false, 0, false
	}
	app.SetTrimCtx(ctxRes.Body, s.App.CtxTrimAllowed(key))
	return ctxRes.Body, ctxRes.TrimApplied, ctxRes.TrimmedCount, true
}
```

| 项目 | 结果 |
|---|---|
| 改模型名 | 否 |
| 改消息 | **是：超预算且开关允许时删消息** |
| 删消息 | **是（条件性）** |
| 改顺序 | 否（保留原顺序，从最早开始删） |
| 改参数 | 是（注入 `__app_trim_allowed` 私有键，发上游前剔除） |

---

### S4 ProxyWithFailover —— 故障切换与真实发送

**源码**：`internal/app/failover_part2.go:13-66`

```go
func (a *App) ProxyWithFailover(ctx context.Context, src map[string]any, body map[string]any, stream bool,
	clientModel string, client *Client, tierHint *int, allowModelSwitch bool, session map[string]string) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))
	bctx := a.buildBindCtx(src, body, client, session)
	retryDeadline := a.retryDeadlineFor(src, clientModel, client)
	var lastFail *AttemptResult
	sessionLocked := false
	...
	if r := a.fallbackChain(ctx, src, body, stream, clientModel, client, tierHint,
		keys, allowModelSwitch, retryDeadline, bctx, sessionLocked, &lastFail); r != nil {
		r.RecvAt = recvAt
		return r
	}
	return buildAllFailedResult(src, lastFail, recvAt, client, clientModel)
}
```

**⚠️ 关键事实（状态：已由源码确认）**：

`body` 在整个 failover 过程中是**同一份引用**，`attempt` 内部调 `BuildRequest` 时
会再次执行 `SourceMapModel`（因为 `BuildRequest` 不重算 model，是 `attempt` 传入的 `body`
里已经含 `PrepareUpstreamRequestEx` 映射好的 `model`）。

**待验证点（推测，尚未验证）**：
切换源后，`body["model"]` 仍是**初始源**映射出的名字。
若源 A 真名 `deepseek-v4-flash`、源 B 真名 `dfmodel`，
切换到源 B 时 `body["model"]` 仍是 `deepseek-v4-flash` —— 源 B 上可能不存在这个模型。

这一点需在 06 文档中深挖。

---

### S5 输出路径

三条路径见 `internal/httpsrv/chat_write.go`：26（失败）/ 63（流式）/ 111（非流式）。

---

## 2. 关键函数全文（本环节涉及）

### 2.1 PrepareUpstreamRequestEx（`prepare_part3.go:13-113`）

```go
func (a *App) PrepareUpstreamRequestEx(body map[string]any, src map[string]any, model string, client *Client) (map[string]any, string) {
	out := copyMap(body)

	// 1) 按源映射模型名
	out["model"] = SourceMapModel(src, model)

	// 2) 通用字段适配（思考 / 输出上限 / 停止词 …）
	adapt := a.AdaptFields(out, AdaptContext{
		App:      a,
		Source:   src,
		SourceID: intOf(src, "id"),
		Model:    model,
		Proto:    strOf(src, "protocol"),
		Compat: ParseKeyCompat(keyOf(client)),
	})
	if adapt.Reject != "" {
		return out, adapt.Reject + "。" + adapt.RejectHint
	}
	out = adapt.Body
	intent := ParseClientIntent(body)

	// 3) tools 归一化
	if tools, ok := out["tools"]; ok {
		if norm := NormalizeTools(tools); norm == nil {
			delete(out, "tools")
		} else {
			out["tools"] = norm
		}
	}

	// 4) reasoning_effort 兜底归一
	proto := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if proto == "workbuddy" || proto == "trae" {
		if v, ok := out["reasoning_effort"]; ok {
			if _, isStr := v.(string); !isStr {
				delete(out, "reasoning_effort")
			}
		}
		out = a.NormalizeRelayEffort(out, src, model)
		out = a.StripRelayThinkConflicts(out, src, model)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}

	// 5) 输出上限收敛
	CapMaxOutputTokens(out)

	// 6) thinking 注入（两级开关）
	if a.effectiveThinkingMode(src, model) == ThinkingModeOff {
		clearThinkFields(out)
	} else if intent.IsZero() {
		a.applyThinkingMode(out, model, src, client)
	}

	return out, ""
}
```

### 2.2 SourceMapModel（`sources_part2.go:155-169`）

```go
func SourceMapModel(src map[string]any, model string) string {
	mapped := model
	// 真名优先：请求名已经是本源真实模型名时不走别名层
	if !SourceDeclaresRealModel(src, model) {
		if real, ok := SourceModelByAlias(src, model); ok {
			mapped = real
		}
	}
	m := jsonMap(strOf(src, "model_map"))
	if v, ok := m[mapped]; ok {
		return v
	}
	return mapped
}
```

**映射是「单跳」还是「多跳」？**

- 别名层：`SourceModelByAlias` 从 `model_aliases` 反查，**一次**
- model_map 层：`m[mapped]` 查一次
- **没有循环，不会递归**（状态：已由源码确认）

---

## 3. 消息数组可能被修改的全部位置（汇总）

| # | 位置 | 触发条件 | 修改方式 |
|---|---|---|---|
| 1 | `chat_preflight.go:62` `ResponsesToChatRequest` | 请求 `/v1/responses` | 结构转换 |
| 2 | `chat_preflight.go:66` `ValidateMessages` | 空 messages + 有 tools | **注入 system** |
| 3 | `contexttrim.go:97-99` `ctxTrimToBudget` | 超预算 + 开关允许 | **从最早删除整轮** |
| 4 | `trae_part4.go:25-40` `TraeTrimMessages` | Trae 协议 + 开关允许 + 超 `context_budget_chars` | **按字符删** |
| 5 | `upstream_part2.go:143-169` `UpstreamNormalizeOpenAIBody` | openai 协议 | **删 `reasoning_content`、assistant null content 改空串** |

**状态：已由源码确认**

---

## 4. 模型名可能被修改的全部位置（汇总）

| # | 位置 | 从 | 到 |
|---|---|---|---|
| 1 | `chat_select.go:29` | `body["model"]` 客户端原值 | `m`（auto 选出的模型） |
| 2 | `chat_select.go:41` | `body["model"]` | `matched`（family 推导，可能是别名） |
| 3 | `chat_select.go:50` | `body["model"]` | `model`（裸名解析结果） |
| 4 | `chat_select.go:59` | `body["model"]` | `bare`（去掉档位前缀） |
| 5 | `prepare_part3.go:17` | `model` | `SourceMapModel(src, model)` → **上游真名** |

**状态：已由源码确认**

---

## 5. 待深挖的疑点（移交 03/05/06 文档）

| # | 疑点 | 移交 |
|---|---|---|
| 1 | `effectiveThinkingMode` 按别名查 `ModelMetaAll` | 03 |
| 2 | `effortJSONCapability` 按别名查 `ModelMetaAll` | 03 |
| 3 | `ResponsesToChatRequest` 是否丢多模态 | 05 |
| 4 | `UpstreamNormalizeOpenAIBody` 无条件删 `reasoning_content` | 05 |
| 5 | 故障切换后 `body["model"]` 是否重算 | 06 |
| 6 | `TraeTrimMessages` 按字符裁剪的激进程度 | 04/05 |

**这些疑点将在后续文档中逐一用源码与生产数据核实。**
