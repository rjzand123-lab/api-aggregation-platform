// 发上游前的一次性整形流水线：模型名 → 字段适配 → tools → 档位 → 上限 → 思考注入。
// 思考开关的判定与注入在 prepare_thinking.go（备源路径单独复用它）。
package app

import (
	"strings"
)

// PrepareUpstreamRequestEx 带拒绝结果的预处理
//
// 为什么要返回 Reject：思考语义无法满足客户端意图时必须**明确报错**，
// 而不能静默降级（详见 thinking_intent.go 的说明）。调用方拿到非空 Reject
// 应直接以 400 返回给客户端。
func (a *App) PrepareUpstreamRequestEx(body map[string]any, src map[string]any, model string, client *Client) (map[string]any, string) {
	out := copyMap(body)

	// 1) 按源映射模型名
	out["model"] = SourceMapModel(src, model)

	// 2) 通用字段适配（思考 / 输出上限 / 停止词 …）
	// 必须基于**客户端原始请求体**识别再改写 out：放在归一之后语义就识别不准了。
	// 反代渠道在 field_adapt.go 里整体透传，不做语义改写。
	adapt := a.AdaptFields(out, AdaptContext{
		App:      a,
		Source:   src,
		SourceID: intOf(src, "id"),
		Model:    model,
		Proto:    strOf(src, "protocol"),
		// 密钥级兼容策略：上游不支持某字段时转换/舍弃/报错，
		// 由管理员在后台密钥里配置（client_keys.compat_json）。
		Compat: ParseKeyCompat(keyOf(client)),
	})
	if adapt.Reject != "" {
		// 把「去哪改」的引导一并带回给客户端，避免只报错不给路径
		return out, adapt.Reject + "。" + adapt.RejectHint
	}
	out = adapt.Body
	intent := ParseClientIntent(body)

	// 3) tools 归一化
	// 必须处理「键存在但值是 null」：SDK 无工具时常显式写 null，原样透传会 400
	// （AMD 源实测 invalid_type）。没有工具的正确表达是字段缺失，不是 null。
	if tools, ok := out["tools"]; ok {
		if norm := NormalizeTools(tools); norm == nil {
			delete(out, "tools")
		} else {
			out["tools"] = norm
		}
	}

	// 4) reasoning_effort 兜底归一（上面的翻译层已处理带意图的场景；
	//    这里只兜「客户端没表达意图、但带了非法值」的残余情况）
	proto := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))

	// 反代渠道：落地思考意图 → 按实测集合归一取值 → 去掉互斥字段。
	// 三件事在 relay_think_tier.go 的 applyRelayThinking 里一次做完，
	// 备源路径（attempt_build.go）调同一个函数，不再各写一遍。
	compat := ParseKeyCompat(keyOf(client))
	if relayProtoPassthrough(proto) {
		out = a.applyRelayThinking(out, src, model, intent, compat)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}
	// 把思考兼容策略带给 400 修复链：原样透传模式不许替调用方换算档位。
	SetThinkPolicy(out, compat.PolicyFor(SemThinking))

	// 5) 输出上限收敛
	CapMaxOutputTokens(out)

	// 6) thinking 注入（两级开关）
	a.applyThinkingGate(out, src, model, intent, keyOf(client))

	return out, ""
}

func toStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
