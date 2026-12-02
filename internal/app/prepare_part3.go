// 本文件由 prepare.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 行数豁免声明：当前 209 行（200-240 区间，未触 240 死线）。
// 拆不动的理由：本文件是「发上游前的一次性整形」单一事务——工具归一、
// 思考档位归一/翻译、输出上限收敛、思考注入必须按固定顺序串行完成，
// 且每一步都读写同一个 body map。拆开就要把 body 与中间判定一路传参，
// 反而把「顺序不能错」这条约束藏进调用链里。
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

// ThinkingMode 取值
const (
	ThinkingModeAuto = 0
	ThinkingModeOn   = 1
	ThinkingModeOff  = 2
)

// applyThinkingMode 按「模型级 → 源级 → 自动」的优先级决定是否注入 thinking
//
// 注意：ThinkingModeOff 不在这里处理。它是源级能力声明，必须无条件生效，
// 由调用方在进入本函数前先判定并清理（见 PrepareUpstreamRequestEx 第 6 步），
// 否则客户端一旦自带 thinking 就会把这个声明压掉。
func (a *App) applyThinkingMode(body map[string]any, model string, src map[string]any, key map[string]any) {
	mode := a.effectiveThinkingMode(src, model)

	if mode == ThinkingModeOn {
		if _, ok := body["thinking"]; !ok {
			body["thinking"] = map[string]any{"type": "enabled"}
		}
		return
	}

	// 自动（旧规则）：密钥开启 ds_opt 且模型名 deepseek 开头才注入。
	// 2026-12-02 修：参数从 client *Client 改为 key map[string]any，让备源路径
	// （prepareForAttempt 之前传 nil）也能读到密钥的 ds_opt——否则切到备源后
	// ds_opt=1 的用户不再注入 thinking，同一对话主源思考、备源不思考，表现变呆。
	dsOpt := intOf(key, "ds_opt")
	if dsOpt != 1 || !strings.HasPrefix(strings.ToLower(model), "deepseek") {
		return
	}
	if _, ok := body["thinking"]; !ok {
		body["thinking"] = map[string]any{"type": "enabled"}
	}
	// 不再注入 temperature=0.1：无需求依据，且是静默改写。0.1 显著抑制多样性，
	// 对需要发散/多方案的场景直接变呆。客户端不传就交给上游默认，符合未指定不干预铁律。
}

// effectiveThinkingMode 模型级优先，其次源级，都未设置则自动
//
// 2026-11-30 修（P1-1）：模型级读取必须用**归一后的源内模型身份**。
// 原实现直接拿请求链路上的 model 查 ModelMetaAll，而该值可能是对外别名
// （family 模式下 SelectFamilyModel 返回的就是别名），于是
// model_meta.thinking_mode 永远读不到，配置形同虚设。
// 与 ModelCapIntFor 的修复是同一类错位，这里补上。
func (a *App) effectiveThinkingMode(src map[string]any, model string) int {
	// 模型级：model_meta.thinking_mode（别名归一后再查）
	if mm := a.ModelMetaAll()[intOf(src, "id")][SourceRequestModelName(src, model)]; mm != nil {
		if mm.ThinkingMode == ThinkingModeOn || mm.ThinkingMode == ThinkingModeOff {
			return mm.ThinkingMode
		}
	}
	// 源级：api_sources.thinking_mode
	switch intOf(src, "thinking_mode") {
	case ThinkingModeOn:
		return ThinkingModeOn
	case ThinkingModeOff:
		return ThinkingModeOff
	}
	return ThinkingModeAuto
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
