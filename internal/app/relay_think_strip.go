// 反代渠道的思考字段去矛盾：只留一个字段，避免给上游发互斥信号。
//
// ## 修的真实故障（2026-11-27 实测）
//
// 用 DSH 的真实请求走完整链路，实测输出：
//
//	输入：reasoning_effort=low, thinking_token_budget=2048
//	输出：reasoning_effort=low, thinking_token_budget=2048   ← 两个都留着
//
// 上游同时收到「低思考」与「思考预算 2048」两个**互斥**信号，
// 行为不可预测：可能按 low 走浅思考，也可能按 budget 走。
//
// ## 为什么反代渠道会漏掉
//
// prepare_part3.go 对反代协议整体跳过 AdaptFields 的语义改写
// （见 field_adapt.go 的 relayProtoPassthrough），理由是「不能把 OpenAI
// 的字段形态套到私有协议上」——这个理由本身是对的。
//
// 但「形态不改」被误用成了「字段全留」：NormalizeRelayEffort 只归一
// reasoning_effort 的**取值**，其余思考字段（thinking / enable_thinking /
// thinking_token_budget / preserve_thinking …）全部原样透传。
// 于是那套精心设计的思考意图统一层对 workbuddy/qoder/trae 完全不起作用。
//
// ## 本模块的边界
//
// 只做**删除**，不新增、不改形态、不改取值：
//
//	保留：该源实测支持的那个字段（由 NormalizeRelayEffort 决定取值）
//	删除：其余所有思考类字段
//
// 这样既尊重「私有协议不套 OpenAI 形态」，又不会让上游收到矛盾信号。
// 没有实测能力数据时**一个字段都不删**——「能力未知」按既有约定透传，
// 不猜（猜错会把本来能用的字段删掉，比留着更糟）。
//
// ## 为什么不顺手改取值
//
// 取值归一是 NormalizeRelayEffort 的职责，它已经做了（按实测档位就近归一）。
// 本模块只负责「留哪个字段」，两件事分开，各自可独立测试与回退。
package app

// relayThinkFieldKeep 该源实测形态对应的「要保留的字段名」
//
// 返回空串表示无法判断该留哪个（调用方应原样返回，不删任何字段）。
//
// 形态到字段名的映射来自 thinking_render.go 的 renderOn/renderOff 实际写出的
// 字段：形态是 reasoning_effort 就写 reasoning_effort，形态是 thinking
// 就写 thinking。这里只做反查，不引入新的形态定义。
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

// StripRelayThinkConflicts 反代渠道的思考字段去矛盾
//
// 返回处理后的 body（未改动时返回原对象，不复制）。
//
// 调用点在 NormalizeRelayEffort 之后：先由那个模块把取值归一好，
// 再由本模块决定留哪个字段。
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
