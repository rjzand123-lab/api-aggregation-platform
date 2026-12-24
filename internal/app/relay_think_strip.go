// 反代渠道的思考字段去矛盾：只留一个字段，避免给上游发互斥信号。
// 反代渠道整体跳过 AdaptFields 语义改写，此前把思考类字段全部透传，上游会同时
// 收到「低思考」与「思考预算」两个互斥信号。本模块只做删除：保留该源实测支持的
// 那个字段，删掉其余思考类字段；能力未知时一个都不删。取值归一是
// NormalizeRelayEffort 的职责，本模块只决定「留哪个字段」。决策记录见提交说明与知识库。
package app

// relayThinkFieldKeep 该源实测形态对应的「要保留的字段名」。
// 空串表示无法判断该留哪个；映射来自 thinking_render.go 的 renderOn/renderOff。
func relayThinkFieldKeep(form thinkFieldForm) string {
	switch form {
	case FormReasoningEffort:
		return "reasoning_effort"
	case FormThinkingObject:
		return "thinking"
	case FormEnableThinking:
		return "enable_thinking"
	case FormNone:
		// 该源不支持思考：一个都不留（全部清掉）
		return ""
	}
	return ""
}

// StripRelayThinkConflicts 反代渠道的思考字段去矛盾（调用点在 NormalizeRelayEffort 之后）。
// 返回处理后的 body（未改动时返回原对象，不复制）。
func (a *App) StripRelayThinkConflicts(body map[string]any, src map[string]any, model string) map[string]any {
	if body == nil || src == nil {
		return body
	}
	// 只处理反代渠道（relayProtoPassthrough）：普通源的思考字段由
	// prepare/effort 链路按能力归一，不经过本函数，所以这里不碰它们。
	if !relayProtoPassthrough(strOf(src, "protocol")) {
		return body
	}

	cap := a.ResolveThinkCapability(src, model)
	if !cap.Known() {
		// 能力未知：不删任何字段。删错的代价（把能用的字段删掉）
		// 比留着更糟，且既有约定就是「未知时透传」。
		return body
	}

	keep := relayThinkFieldKeep(cap.Form)
	// 思考预算字段与些档位字段不互斥：它是额度不是开关，留着才能让上游少想。
	budgetKeep := map[string]bool{"thinking_token_budget": true, "thinking_budget": true}
	// workBuddy 只认开关不认档位：applyRelayThinkTier 写的 thinking.type:disabled
	// 必须留下，否则会被「保留 reasoning_effort」逻辑删掉、上游又照常思考。
	if lowerTrim(strOf(src, "protocol")) == "workbuddy" {
		if th, ok := body["thinking"].(map[string]any); ok && strOf(th, "type") == "disabled" {
			return body
		}
	}

	// 先数一下有几个思考字段：<=1 个且就是要保留的那个 → 无需改动
	present := make([]string, 0, len(thinkFields))
	for _, f := range thinkFields {
		if _, ok := body[f]; ok {
			present = append(present, f)
		}
	}
	if len(present) == 0 {
		return body
	}
	if len(present) == 1 && present[0] == keep {
		return body // 已经是唯一且正确的字段，一个字节都不改
	}

	nb := copyMap(body)
	for _, f := range present {
		if f == keep {
			continue
		}
		if budgetKeep[f] {
			continue
		}
		delete(nb, f)
	}
	return nb
}
