// 思考意图 → 上游字段的翻译层
//
// 接 thinking_intent.go：那里把客户端 N 种表达归一成 ThinkingIntent，
// 本文件负责按「该源实际认的形态」翻译成上游字段。
//
// 三条铁律：
//
//  1. **不静默降级**。客户端明确要「不思考」而上游无法表达时，返回错误，
//     绝不装作成功——否则客户端以为自己关掉了，实际拿到思考结果，
//     延迟与成本都走偏，却无从察觉（比直接 400 危险得多）。
//
//  2. **未指定不干预**。客户端没提思考时一个字都不加，完全交给上游默认。
//     线上各源默认行为不同，强行统一会突然改变所有现有用户的行为。
//
//  3. **形态按源走**。同一个「不思考」，对 thinking_object 源发
//     {"type":"disabled"}，对 reasoning_effort 源发 "none"，
//     对 enable_thinking 源发 false——各说各的方言，别混着发。
package app

// ThinkCapability 某个源/模型对思考的支持能力
//
// 由自动探测得出（见 ProbeThinkCapability），探测失败时回退到
// 源配置的手动设定。Zero 值表示「未知」，此时按最保守策略处理：
// 只发最通用的形态，且不声称能关闭。
type ThinkCapability struct {
	// Form 该上游接受的思考表达形态
	Form thinkFieldForm
	// CanDisable 能否显式关闭思考
	//
	// 很多上游只能「开启但不可关」，此时客户端要关闭只能报错——
	// 而不是发一个它ignore的字段假装关闭了。
	CanDisable bool
	// CanDisableKnown 上面那个 CanDisable 是「实测/配置出来的」还是「没测过」
	//
	// 零值 = 没测过。必须区分：没测过时发关闭是安全的（上游可能能关），
	// 测过且为 false 才该提前降级，否则就是改造前那个「关了还在思考」的 bug。
	CanDisableKnown bool
	// Efforts 该上游支持的强度档位（空表示不支持调档）
	Efforts []Effort
	// DefaultOn 不传思考字段时上游默认是否开启（仅用于诊断展示）
	DefaultOn bool
}

// Known 能力是否已知（探测或手动配置过）
func (c ThinkCapability) Known() bool {
	return c.Form != ""
}

// Unsupported 该源**明确**不支持思考（区别于「未知」）
//
// 这个区分很关键：
//   - 未知（Form == ""）  → 不敢动，原样透传客户端字段
//   - 明确不支持（FormNone）→ 走兼容策略：转换 / 舍弃 / 报错引导
//
// 早期实现把 FormNone 归入「未知」，导致上游明确不支持时
// 网关仍按基线猜一个形态发出去，三种兼容策略全部失效。
func (c ThinkCapability) Unsupported() bool {
	return c.Form == FormNone
}

// ThinkRenderResult 翻译结果
type ThinkRenderResult struct {
	// Body 翻译后的请求体（未改动时为原 body）
	Body map[string]any
	// Applied 是否改动了 body
	Applied bool
	// Reject 非空表示无法满足客户端意图，须拒绝请求
	Reject string
	// Note 诊断说明（落日志，便于回答「这次到底怎么处理的」）
	Note string
}

// thinkFields 客户端可能用来表达思考的所有顶层字段
var thinkFields = []string{
	"thinking",
	"reasoning_effort",
	"reasoning",
	"enable_thinking",
	"preserve_thinking",
	"thinking_token_budget",
	"thinking_budget",
	"return_reasoning",
	"include_reasoning",
}

// clearThinkFields 摘除所有思考类字段，返回是否真的删了东西
func clearThinkFields(body map[string]any) bool {
	changed := false
	for _, f := range thinkFields {
		if _, ok := body[f]; ok {
			delete(body, f)
			changed = true
		}
	}
	return changed
}
