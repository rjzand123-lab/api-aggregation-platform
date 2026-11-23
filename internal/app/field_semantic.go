// 通用字段适配层：语义与接口定义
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
// 文件划分（按职责，禁止堆在一个文件里）：
//
//	field_semantic.go    ← 本文件：语义标识、Codec 接口、上下文结构
//	field_adapt.go         流水线调度（AdaptFields）
//	field_codecs.go        各语义的编解码器实现
//	field_baseline.go      内置 OpenAI 基线
//	field_form.go          形态记忆（某源认哪种字段形态）
//	field_reject.go        上游拒绝识别与学习
package app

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
	// Compat 该密钥的兼容策略（上游不支持时怎么办），见 field_compat.go
	Compat ClientKeyCompat
}

// AdaptResult 适配结果
type AdaptResult struct {
	// Body 适配后的请求体
	Body map[string]any
	// Notes 每个语义的处理说明（落日志，便于回答「这次到底动了什么」）
	Notes []string
	// Reject 非空表示无法满足客户端意图，须拒绝
	Reject string
	// RejectHint 拒绝时给用户的引导（哪个字段、去哪设置）
	RejectHint string
	// Applied 是否真的改动了请求体
	Applied bool
}

// keyOf 取密钥行（nil 安全）
func keyOf(client *Client) map[string]any {
	if client == nil {
		return nil
	}
	return client.Key
}
