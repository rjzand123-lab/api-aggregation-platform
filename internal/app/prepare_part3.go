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

	// 反代渠道统一翻译「思考意图 → 档位」：这些协议不认 thinking 字段形态，
	// 只认各自的档位字段，客户端只发 thinking 时意图会丢失、按上游默认走。
	// 逐个协议补必然漏（有七个），故在此统一翻译一次。
	// 档位落地见 relay_think_tier.go：关闭与低档也在那里，不只是「要思考」。
	if relayProtoPassthrough(proto) {
		out = a.applyRelayThinkTier(out, src, model, intent)
	}

	if proto == "workbuddy" || proto == "trae" {
		if v, ok := out["reasoning_effort"]; ok {
			if _, isStr := v.(string); !isStr {
				delete(out, "reasoning_effort")
			}
		}
		// 反代渠道不做语义改写（字段形态一律不动），但**取值**仍需按实测能力
		// 归一到该源支持的最接近档。实测案例：WorkBuddy 的客户端发 low，
		// 而这类网关最低只认 high，low 被上游按自己的默认处理，
		// 表现为「明明开了思考却明显变傻」（见 relay_effort_normalize.go）。
		out = a.NormalizeRelayEffort(out, src, model)
		// 思考字段去矛盾：只留该源实测支持的那一个（NormalizeRelayEffort 只归一
		// 取值、不删多余字段，互斥字段会一起透传）。详见 relay_think_strip.go。
		out = a.StripRelayThinkConflicts(out, src, model)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}

	// 5) 输出上限收敛
	CapMaxOutputTokens(out)

	// 6) thinking 注入（两级开关）
	// 「从不发送」是源级能力声明，必须无条件生效（曾套在 intent.IsZero() 里，
	// 客户端一带 thinking 就被压掉 → 上游 400）。它清的是**全部**思考类字段，
	// 不只 thinking：客户端会换 enable_thinking / preserve_thinking 等方言。
	if a.effectiveThinkingMode(src, model) == ThinkingModeOff {
		clearThinkFields(out)
	} else if intent.IsZero() {
		var ck map[string]any
		if client != nil {
			ck = client.Key
		}
		a.applyThinkingMode(out, model, src, ck)
	}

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
