// 发上游前的一次性整形流水线：模型名映射 → 字段适配 → tools 归一 →
// 思考档位归一/翻译 → 输出上限收敛 → 思考注入。
//
// 本文件由 prepare.go 按职责拆分而来。「思考开关」的档位判定与注入
// （applyThinkingMode / effectiveThinkingMode / ThinkingMode 常量）原先也在这里，
// 已按职责拆到 prepare_thinking.go：那是被备源路径（attempt_build.go）
// 单独复用的能力，与「按顺序整形一个 body」不是同一件事。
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
	//
	// 统一走 field_adapt.go 的流水线：识别语义 → 归一 → 按上游形态渲染。
	// 顺序很关键：必须基于**客户端原始请求体**（body）识别，再改写 out；
	// 若放在各字段归一之后，客户端那些非标准表达已经被前面的逻辑动过，
	// 语义就识别不准了。
	//
	// 反代渠道（workbuddy/trae 等）内部直接原样透传，不做语义改写。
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
	//
	// 必须处理「键存在但值是 null」这种形态：`out["tools"]` 用两值取法拿到的
	// tools 是 nil，早期条件写成 `ok && tools != nil` 就直接跳过了整段，
	// **null 原样透传给上游**。实测后果（AMD 源）：
	//   400 {"issues":[{"code":"invalid_type","expected":"array",
	//        "received":"null","path":["tools"]}]}
	// 很多 SDK 在没有工具时会把字段显式写成 null 而不是省略，所以这不是
	// 边缘情况而是高频路径。统一口径：只要归一后拿不到有效数组，就删掉该键
	// ——「没有工具」的正确表达是字段缺失，不是 null，也不是空数组。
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

	// 反代渠道统一补一次「思考意图 → 档位」翻译（2026-11-30）。
	//
	// 这些协议不认 OpenAI 的 thinking 字段形态，只认各自的档位字段
	// （Trae 走 custom_model.reasoning_effort_level，其余走 reasoning_effort）。
	// 客户端只发 thinking:{type:enabled} 时，意图会在整条链路上丢失，
	// 上游按自己的默认（多数是不思考）处理 —— 表现就是「明显变呆」。
	//
	// 放在这里而不是逐个协议里改：反代协议有七个，逐个补必然漏，
	// 而「客户端要思考」这层语义与协议无关，入口统一翻译一次即可。
	if relayProtoPassthrough(proto) {
		if _, has := out["reasoning_effort"]; !has {
			if it := ParseClientIntent(out); it.Want == ThinkOn && it.Effort != EffortNone {
				out["reasoning_effort"] = "high"
			}
		}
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
		// 思考字段去矛盾（2026-11-27）：只留该源实测支持的那一个。
		//
		// 实测故障：客户端同时发 reasoning_effort=low 与 thinking_token_budget=2048，
		// 两者互斥，上游行为不可预测。NormalizeRelayEffort 只归一取值，
		// 不删多余字段，所以矛盾字段会一起透传上去。
		// 详见 relay_think_strip.go。
		out = a.StripRelayThinkConflicts(out, src, model)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}

	// 5) 输出上限收敛
	CapMaxOutputTokens(out)

	// 6) thinking 注入（两级开关）
	//
	// 「从不发送」（thinking_mode=2）是源级的**能力声明**——管理员明确说
	// 该源不吃 thinking 字段，与客户端意图无关，必须无条件生效。
	//
	// 早期实现把整段都套在 intent.IsZero() 里，于是客户端只要带上 thinking，
	// 这个声明就被整个压掉：请求照发、上游 400，管理员在后台看到的设置
	// 仿佛完全没生效（2026-11-23 AMD 源实测，连续 3 次 400）：
	//
	//	"thinking" is not supported on /v1/chat/completions and was not applied.
	//
	// 「总是发送」与「自动」才只在客户端未表达意图时介入，避免覆盖
	// 上面翻译层已经算好的结果。
	// 「从不发送」清的是**全部**思考类字段而不只是 thinking：客户端可能换用
	// enable_thinking / preserve_thinking / reasoning 等方言表达同一意图，
	// 只删 thinking 会漏掉它们，严格上游照样 400。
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
