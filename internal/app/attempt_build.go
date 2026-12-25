// 单次上游尝试的独立构建：备用源、同源换模型、降级重试都从 RawRequest 重走一遍。
// 不变式：I1 每次深拷贝不读上一次产物；I2 模型身份统一解析；I3 预算与输出上限
// 用本次源的能力重算；I4 原地修改只发生在本次副本上。旧路径
// （PrepareUpstreamRequestEx + ClampMaxOutput + CtxApply）仍负责主源首建与协议校验。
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
// 禁止「copyMap(上一次的 Body) + 改 model」写法。Reject 非空表示本次不可发送。
func (a *App) BuildAttemptRequest(in AttemptBuildInput) *AttemptRequest {
	if in.Raw == nil {
		return &AttemptRequest{Reject: "内部错误：缺少原始请求快照"}
	}
	src := in.Source
	if src == nil {
		return &AttemptRequest{Reject: "内部错误：缺少上游源"}
	}

	// ① 统一解析模型身份（唯一入口，绑定/别名/能力归属都在此收口）
	id := a.ResolveModelIdentityFor(src, in.ClientModel)

	// ② 从原始请求深拷贝一份独立副本（I1：绝不以上一次的产物为输入）
	body := in.Raw.CloneBody()
	if body == nil {
		return &AttemptRequest{Reject: "内部错误：原始请求为空"}
	}

	at := &AttemptRequest{
		SourceID:        intOf(src, "id"),
		ProviderID:      id.ProviderID,
		BindingID:       id.BindingID,
		UpstreamVersion: id.UpstreamVersion,
		Source:          src,
		Identity:        id,
		Body:            body,
		AttemptNumber:   in.AttemptNumber,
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
		at.TrimInfo = res.TrimInfo
		at.Budget = res.Budget
		if res.TrimInfo != nil {
			// 旧字段由 TrimInfo 推导，保证两套字段口径一致
			at.TrimApplied = true
			at.TrimmedCount = res.TrimInfo.BeforeMessages - res.TrimInfo.AfterMessages
		}
	}

	// ⑥ 把「本次是否允许裁剪」传给协议层（Trae 有自己的字符预算裁剪）
	SetTrimCtx(at.Body, a.CtxTrimAuthorized(in.Key))
	// ⑦ 能力快照：拿到 EffectiveCapability 时按开关写快照并带回 id
	at.CapabilitySnapshotID = a.SnapshotForIdentity(id.SourceID, id)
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

	// 4) 思考处理（按本次源的能力）
	// 反代渠道走与主源同一个入口，避免两处顺序各写一遍后悄悄分叉。
	proto := lowerTrim(strOf(src, "protocol"))
	compat := ParseKeyCompat(key)
	if relayProtoPassthrough(proto) {
		out = a.applyRelayThinking(out, src, id.CapabilityModelID, intent, compat)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}
	SetThinkPolicy(out, compat.PolicyFor(SemThinking))

	// 5) 输出上限收敛（静态上限，与源无关）
	CapMaxOutputTokens(out)

	// 6) thinking 注入/清除（按本次源的能力；能力身份用 CapabilityModelID）
	a.applyThinkingGate(out, src, id.CapabilityModelID, intent, key)

	// 7) 按渠道改写 system/developer 里的客户端身份句
	a.applyPromptUnflag(out, src)

	return out, ""
}
