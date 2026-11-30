// 单次上游尝试的独立构建（2026-11-30 架构改造 · 阶段 1 核心）
//
// ## 为什么必须有这个入口
//
// 改造前的故障转移（failover_part3.go:86-95）：
//
//	backupBody := copyMap(body)                          // body 已是 upBody（已处理）
//	backupBody["model"] = SourceMapModel(next, clientModel)
//	// 没有任何能力查询 / 预算重算 / 输出限制
//
// 于是备用源继承主源的全部处理结果：裁剪过的 messages、封顶过的 max_tokens、
// 归一过的 tools 与 reasoning_effort、注入或清除过的 thinking。
//
// 生产实证（2026-11-30，同一段对话）：
//
//	源 79：发送 620 条消息，不裁剪（窗口 NULL → 不判定）
//	源 299：发送 81 条，裁掉 541 条（窗口 180000）
//
// 备用源即使窗口更大，也只能拿到主源裁剩的内容。
//
// ## 本入口保证的不变式
//
//	I1. 每次调用都从 RawRequest.Body 深拷贝开始，不读取任何上一次的产物。
//	I2. 模型身份由 ResolveModelIdentity 统一解析，能力查询用 CapabilityModelID。
//	I3. 上下文预算与输出限制都用**本次源**的能力重新计算。
//	I4. 任何原地修改只发生在本次副本上，RawRequest 不受影响。
//
// ## 与旧路径的关系
//
// 旧路径（chatPrepare 里的 PrepareUpstreamRequestEx + ClampMaxOutput + CtxApply）
// 仍然保留：它是「主源第一次构建」的既有实现，且承担协议校验与参数拒绝。
// 本入口复用同一批底层函数，只是把它们组织成「从 RawRequest 重新走一遍」，
// 从而让备用源/同源换模型/降级重试都能得到与主源同等的构建质量。
package app

// AttemptBuildInput 构建一次尝试所需的输入
type AttemptBuildInput struct {
	// Raw 不可变原始请求
	Raw *RawRequest
	// Source 本次选定的上游源
	Source map[string]any
	// ClientModel 客户端请求的模型名（别名）
	ClientModel string
	// Key 本次使用的客户端密钥行（可为 nil）
	Key map[string]any
	// AttemptNumber 第几次尝试（从 1 开始）
	AttemptNumber int
	// SkipCtxBudget 为 true 时跳过上下文预算（仅用于「只做协议准备」的场景）
	SkipCtxBudget bool
}

// BuildAttemptRequest 从原始请求独立构建一次上游尝试
//
// 主源、备用源、同源换模型、降级重试**都必须**调用本函数。
// 禁止使用「copyMap(上一次的 Body) + 改 model 字段」的写法。
//
// 返回的 AttemptRequest.Reject 非空表示本次尝试不可发送（应换源或直接拒绝）。
func (a *App) BuildAttemptRequest(in AttemptBuildInput) *AttemptRequest {
	if in.Raw == nil {
		return &AttemptRequest{Reject: "内部错误：缺少原始请求快照"}
	}
	src := in.Source
	if src == nil {
		return &AttemptRequest{Reject: "内部错误：缺少上游源"}
	}

	// ① 统一解析模型身份（唯一入口，不允许各功能自行猜）
	id := ResolveModelIdentity(src, in.ClientModel)

	// ② 从原始请求深拷贝一份独立副本（I1：绝不以上一次的产物为输入）
	body := in.Raw.CloneBody()
	if body == nil {
		return &AttemptRequest{Reject: "内部错误：原始请求为空"}
	}

	at := &AttemptRequest{
		SourceID:      intOf(src, "id"),
		Source:        src,
		Identity:      id,
		Body:          body,
		AttemptNumber: in.AttemptNumber,
	}

	// ③ 协议准备（字段适配 / tools 归一 / reasoning / thinking / 输出上限）
	prepared, reject := a.prepareForAttempt(body, src, id, in.Key)
	at.Body = prepared
	if reject != "" {
		at.Reject = reject
		return at
	}

	// ④ 输出上限封顶（用**本次源**的能力）
	a.ClampMaxOutput(at.Body, src, id.CapabilityModelID)

	// ⑤ 上下文预算（用**本次源**的能力；窗口未知则放行并记告警）
	if !in.SkipCtxBudget {
		res := a.CtxApply(at.Body, src, id.CapabilityModelID, in.Key)
		if res.Reject != "" {
			at.Reject = res.Reject
			return at
		}
		at.Body = res.Body
		at.TrimApplied = res.TrimApplied
		at.TrimmedCount = res.TrimmedCount
	}

	// ⑥ 把「本次是否允许裁剪」传给协议层（Trae 有自己的字符预算裁剪）
	SetTrimCtx(at.Body, a.CtxTrimAllowed(in.Key))
	return at
}

// prepareForAttempt 协议准备：字段适配 + 归一化 + 思考处理
//
// 与 PrepareUpstreamRequestEx 的区别：模型名使用已解析的 UpstreamModel，
// 能力查询使用 CapabilityModelID，且不做 copyMap（调用方已给独立副本）。
func (a *App) prepareForAttempt(body, src map[string]any, id ModelIdentity, key map[string]any) (map[string]any, string) {
	out := body

	// 1) 上游模型名（已由身份解析给出，不再走 SourceMapModel 二次解析）
	out["model"] = id.UpstreamModelNameOf()

	// 2) 通用字段适配（思考 / 停止词 / 工具格式 …）
	adapt := a.AdaptFields(out, AdaptContext{
		App:      a,
		Source:   src,
		SourceID: id.SourceID,
		Model:    id.CapabilityModelID,
		Proto:    strOf(src, "protocol"),
		Compat:   ParseKeyCompat(key),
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

	// 4) reasoning_effort 归一（按本次源的能力）
	proto := lowerTrim(strOf(src, "protocol"))
	if proto == "workbuddy" || proto == "trae" {
		if v, ok := out["reasoning_effort"]; ok {
			if _, isStr := v.(string); !isStr {
				delete(out, "reasoning_effort")
			}
		}
		out = a.NormalizeRelayEffort(out, src, id.CapabilityModelID)
		out = a.StripRelayThinkConflicts(out, src, id.CapabilityModelID)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}

	// 5) 输出上限收敛（静态上限，与源无关）
	CapMaxOutputTokens(out)

	// 6) thinking 注入/清除（按本次源的能力；能力身份用 CapabilityModelID）
	if a.effectiveThinkingMode(src, id.CapabilityModelID) == ThinkingModeOff {
		clearThinkFields(out)
	} else if intent.IsZero() {
		a.applyThinkingMode(out, id.CapabilityModelID, src, nil)
	}

	return out, ""
}
