// 通用字段适配层（Field Adaptation Layer）
//
// 解决的问题：客户端与上游对**同一语义**用不同字段名/不同取值表达。
// 此前网关只有零散的字段级处理（tools 归一化、reasoning_effort 归一化、
// thinking 注入…各写各的），没有统一机制，于是：
//
//   - 同一个语义在 N 处重复实现，改一处漏一处
//   - 新出现的客户端字段无人处理，原样透传 → 严格上游 400 或静默失效
//   - 无法回答「这个字段到底发给上游了没有、为什么这次没生效」
//
// 本层把「字段适配」抽象成四步流水线，任何语义（思考、输出格式、工具调用…）
// 都走同一套机制：
//
//	① 识别（Detect）  从客户端请求体认出「用户想表达哪个语义、取什么值」
//	② 归一（Normalize）折算成网关内部统一值，抹平各家写法差异
//	③ 渲染（Render）  按该上游实际认的形态写回请求体
//	④ 记忆（Learn）   把「某源不认某字段」记下来，下次直接套用，不再试错
//
// 与思考专项的关系：thinking_intent.go / thinking_render.go 是本层的一个
// **具体实例**（语义最复杂、需要探测能力），不是特例。新增语义只要实现
// FieldCodec 接口即可接入同一条流水线。
package app

import (
	"strings"
)

// FieldSemantic 语义标识（一条流水线处理一种语义）
type FieldSemantic string

const (
	// SemThinking 思考开关与强度
	SemThinking FieldSemantic = "thinking"
	// SemOutputFormat 结构化输出（response_format / json_mode / json_schema）
	SemOutputFormat FieldSemantic = "output_format"
	// SemToolChoice 工具调用策略（tool_choice 的多种写法）
	SemToolChoice FieldSemantic = "tool_choice"
	// SemMaxTokens 输出上限（max_tokens / max_completion_tokens / max_output_tokens）
	SemMaxTokens FieldSemantic = "max_tokens"
	// SemStop 停止词（stop / stop_sequences）
	SemStop FieldSemantic = "stop"
)

// FieldCodec 一种语义的编解码器
//
// 实现者只需关心「本语义」的识别与渲染，通用流水线负责清理、
// 记忆、日志与降级决策。
type FieldCodec interface {
	// Semantic 语义标识
	Semantic() FieldSemantic
	// Fields 该语义可能用到的所有客户端字段名（用于统一清理）
	Fields() []string
	// Detect 从客户端请求体识别出内部统一值；ok=false 表示客户端没表达该语义
	Detect(body map[string]any) (value any, ok bool)
	// Render 按上游形态把内部值写回请求体；返回 false 表示该上游无法表达
	//
	// form 来自能力探测（该源认哪一种字段形态）。
	Render(body map[string]any, value any, form string) bool
}

// AdaptContext 一次适配所需的上下文
type AdaptContext struct {
	App      *App
	Source   map[string]any
	SourceID int
	Model    string
	// Proto 上游协议（openai / workbuddy / trae …），决定是否原样透传
	Proto string
}

// AdaptResult 适配结果
type AdaptResult struct {
	// Body 适配后的请求体
	Body map[string]any
	// Notes 每个语义的处理说明（落日志，便于回答「这次到底动了什么」）
	Notes []string
	// Reject 非空表示无法满足客户端意图，须拒绝
	Reject string
	// Applied 是否真的改动了请求体
	Applied bool
}

// relayProtoPassthrough 反代渠道原样透传（它们有各自的私有协议，
// 网关不该按 OpenAI 语义改写；见 prepare.go 里 workbuddy/trae 的历史处理）
func relayProtoPassthrough(proto string) bool {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "workbuddy", "trae", "qoder", "gemini-cli", "kiro", "iflow":
		return true
	}
	return false
}

// AdaptFields 通用字段适配主入口
//
// 流水线：对每种语义 → 识别 → 归一 → 渲染 → 记忆。
// 语义之间的处理相互独立；任一语义拒绝即整体拒绝（宁可明确报错）。
func (a *App) AdaptFields(body map[string]any, ctx AdaptContext) AdaptResult {
	res := AdaptResult{Body: body}

	// 反代渠道：原样透传，不做语义改写。
	//
	// 这些渠道的私有协议与 OpenAI 语义并不等价（例如 trae 的 thinking 是
	// 它自己的层级），按 OpenAI 语义改写反而会破坏它们。
	if relayProtoPassthrough(ctx.Proto) {
		return res
	}

	// 已探测出的「该源不认的字段」：先记下来，渲染时避开
	unsupported := a.UnsupportedFields(ctx.SourceID)

	for _, codec := range allFieldCodecs() {
		// ① 识别
		value, ok := codec.Detect(body)
		if !ok {
			continue
		}
		// ② 归一由 codec.Detect 内部完成（返回的已是内部统一值）
		//
		// ③ 渲染：先摘掉该语义的所有客户端字段，再按目标形态重建
		cleaned := copyMap(res.Body)
		removedAny := false
		for _, f := range codec.Fields() {
			if _, has := cleaned[f]; has {
				delete(cleaned, f)
				removedAny = true
			}
		}
		form := a.fieldFormFor(ctx, codec.Semantic())
		if form == "" {
			// 形态未知：不敢动，保留客户端原字段（清掉的不算）
			res.Notes = append(res.Notes,
				string(codec.Semantic())+"：上游形态未知，原样透传")
			continue
		}
		// 思考语义：渲染前先查能力，别等发出去被上游拒绝
		//
		// 这一步是「学到就记住」的落地点：探测/历史失败已确认该源不能关闭
		// 思考时，直接返回明确错误，不再白打一次上游。
		if codec.Semantic() == SemThinking {
			if intent, ok := value.(ThinkingIntent); ok && intent.Want == ThinkOff {
				cap := a.ResolveThinkCapability(ctx.Source, ctx.Model)
				if cap.Known() && !cap.CanDisable {
					res.Reject = "模型 " + ctx.Model + " 所在渠道不支持关闭思考" +
						"（客户端通过 " + intent.Source + " 要求不思考）。" +
						"请改用支持该能力的模型，或移除该参数后重试"
					return res
				}
			}
		}
		if a.fieldUnsupported(unsupported, codec.Semantic()) {
			// 已知该源不认这个语义的相关字段：跳过渲染，避免必然 400
			res.Notes = append(res.Notes,
				string(codec.Semantic())+"：该源已知不支持，已跳过")
			res.Body = cleaned
			res.Applied = res.Applied || removedAny
			continue
		}
		if !codec.Render(cleaned, value, form) {
			// 无法渲染：思考语义属于「必须明确报错」，其余按上游默认。
			//
			// 为什么思考要拒绝而不是降级：客户端要「不思考」而上游只能思考时，
			// 静默放行会让它拿到与预期相反的结果（延迟、成本、代码质量全走偏），
			// 比直接报错更难发现（详见 thinking_intent.go 的三条铁律）。
			if codec.Semantic() == SemThinking {
				if intent, ok := value.(ThinkingIntent); ok && intent.Want == ThinkOff {
					res.Reject = "模型 " + ctx.Model + " 所在渠道不支持关闭思考" +
						"（客户端通过 " + intent.Source + " 要求不思考）。" +
						"请改用支持该能力的模型，或移除该参数后重试"
					return res
				}
			}
			res.Notes = append(res.Notes,
				string(codec.Semantic())+"：该源无法表达该语义，按上游默认")
			res.Body = cleaned
			res.Applied = res.Applied || removedAny
			continue
		}
		res.Body = cleaned
		res.Applied = true
		res.Notes = append(res.Notes,
			string(codec.Semantic())+"：已按 "+form+" 渲染")
	}
	return res
}

// fieldUnsupported 该语义是否在该源的不支持清单里
func (a *App) fieldUnsupported(unsupported []string, sem FieldSemantic) bool {
	for _, f := range unsupported {
		if strings.HasPrefix(f, "sem:") && FieldSemantic(strings.TrimPrefix(f, "sem:")) == sem {
			return true
		}
	}
	return false
}

// fieldFormFor 取该源对某语义的字段形态
//
// 思考语义有专门的探测缓存（thinkcap），其它语义暂用「按客户端形态猜测」，
// 探测跑过之后会逐步补上（见 ProbeFieldForm）。
func (a *App) fieldFormFor(ctx AdaptContext, sem FieldSemantic) string {
	switch sem {
	case SemThinking:
		// 思考优先用能力探测结果（最准），没有则回落到内置基线
		cap := a.ResolveThinkCapability(ctx.Source, ctx.Model)
		if cap.Known() {
			return string(cap.Form)
		}
		// 能力未知时，用基线给一个默认形态。
		//
		// 这样「新加源、还没探测」也有合理行为，而不是一律原样透传。
		// 基线取自实测：OpenAI 兼容协议下 thinking.type 三家样本全认。
		return BaselineFieldForm(strOf(ctx.Source, "protocol"), sem)
	}
	// 其它语义：探测缓存 → 内置基线 → 未知
	if form := a.CachedFieldForm(ctx.SourceID, string(sem)); form != "" {
		return form
	}
	return BaselineFieldForm(strOf(ctx.Source, "protocol"), sem)
}

// allFieldCodecs 当前注册的所有语义编解码器
//
// 新增语义只要在这里注册即可接入流水线，无需改动调用方。
func allFieldCodecs() []FieldCodec {
	return []FieldCodec{
		thinkingCodec{},
		maxTokensCodec{},
		stopCodec{},
	}
}

// ---------------------------------------------------------------- 形态记忆

// fieldFormKey 某源对某语义的字段形态缓存键
func fieldFormKey(sourceID int, sem string) string {
	return "fldform:" + itoa(sourceID) + ":" + sem
}

// CachedFieldForm 读该源对某语义的字段形态（无记录返回空串=未知）
func (a *App) CachedFieldForm(sourceID int, sem string) string {
	if sourceID <= 0 || sem == "" {
		return ""
	}
	v, err := a.Redis.Get(fieldFormKey(sourceID, sem))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// SaveFieldForm 记住该源对某语义的字段形态
//
// TTL 24h：上游可能升级（以前不认的字段后来认了），不宜永久固化。
func (a *App) SaveFieldForm(sourceID int, sem, form string) {
	if sourceID <= 0 || sem == "" || form == "" {
		return
	}
	a.Redis.SetEX(fieldFormKey(sourceID, sem), 86400, form)
}

// MarkSemanticUnsupported 记住「该源不认某语义」，后续请求直接跳过
//
// 与 markUnsupportedFields 的区别：后者记字段名（用于 400 降级），
// 这里记语义（用于流水线提前跳过，避免每次都在渲染后再撞 400）。
func (a *App) MarkSemanticUnsupported(sourceID int, sem FieldSemantic) {
	if sourceID <= 0 || sem == "" {
		return
	}
	a.markUnsupportedFields(sourceID, []string{"sem:" + string(sem)})
}

// ThinkingDisableRejected 判断上游错误是否明确表示「不支持关闭思考」
//
// 实测样例（moss / api.mosi.cn）：
//
//	{"error":{"message":"Nex request rejected: Nex does not support disabling thinking",...}}
//
// 为什么要专门识别：网关按客户端意图翻译成「关闭思考」后，上游可能
// 明确拒绝——这不是网关翻译错了，而是该源**确实没有这个能力**。
// 识别出来后做两件事：
//  1. 记住该源不支持关闭思考（下次直接拒绝，不再白打一次上游）
//  2. 给客户端一条能看懂的错误，而不是「请求参数不被上游接受」这种笼统提示
func ThinkingDisableRejected(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	low := lowerTrim(string(body))
	for _, kw := range []string{
		"does not support disabling thinking",
		"cannot disable thinking",
		"thinking cannot be disabled",
		"不支持关闭思考",
		"无法关闭思考",
		"thinking is required",
	} {
		if lowerTrim(kw) != "" && containsFold(low, lowerTrim(kw)) {
			return true
		}
	}
	return false
}

// containsFold 大小写不敏感包含（调用方已 lowerTrim，这里保持简单）
func containsFold(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	hlen, nlen := len(haystack), len(needle)
	if nlen > hlen {
		return false
	}
	for i := 0; i+nlen <= hlen; i++ {
		if haystack[i:i+nlen] == needle {
			return true
		}
	}
	return false
}

// recordThinkingDisableUnsupported 记住该源不支持关闭思考
//
// 同时把 thinkcap 的 CanDisable 置为 false，让后续请求直接走 Reject 分支。
func (a *App) recordThinkingDisableUnsupported(sourceID int, model string) {
	if sourceID <= 0 {
		return
	}
	cap := a.CachedThinkCapability(sourceID, model)
	if cap.Known() {
		cap.CanDisable = false
		a.SaveThinkCapability(sourceID, model, cap)
	} else {
		// 能力未知但也确认了「不能关」：记一条最保守的能力
		a.SaveThinkCapability(sourceID, model, ThinkCapability{
			Form:       FormThinkingObject,
			CanDisable: false,
		})
	}
	a.MarkSemanticUnsupported(sourceID, "")
}
