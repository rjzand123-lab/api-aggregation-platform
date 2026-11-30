// 请求不可变与深拷贝基础设施（2026-11-30 架构改造 · 阶段 1）
//
// ## 为什么需要这一层
//
// 2026-11-30 专项审查确认了三个互相叠加的缺陷：
//
//	① 原始请求在故障转移前丢失
//	   chatForward 只接收 upBody（已经过 AdaptFields / tools 归一 /
//	   reasoning 归一 / CapOutput / thinking / ClampMaxOutput / CtxApply 裁剪）。
//	   备用源只能拿到主源处理后的结果，无法恢复被裁掉的历史。
//
//	② copyMap 是浅拷贝
//	   auth_part2.go:120 只复制最外层 map，messages 数组及其元素、tools 数组
//	   在新旧 body 之间共享同一底层对象。而 UpstreamNormalizeOpenAIBody 会
//	   原地 delete(mm, "reasoning_content")，第一次构建请求就把原对象改了。
//
//	③ 因此「备用源重新构建」在实现上做不到
//	   即使调用方想重建，也没有可用的原始数据。
//
// ## 本文件提供什么
//
//   - CloneJSONMap：真正的深拷贝（map/slice/基础类型/nil 全覆盖）
//   - RawRequest：不可变原始请求快照（建立后只读）
//   - AttemptRequest：单次上游尝试的独立请求
//   - BuildAttemptRequest：从 RawRequest 独立构建本次尝试的统一入口
//
// ## 不变式（Invariants）
//
//   I1. RawRequest.Body 建立后不得被任何下游函数原地修改。
//   I2. 每次 AttemptRequest 的 Body 必须由 RawRequest.Body 深拷贝派生，
//       禁止以上一次 AttemptRequest.Body 为输入。
//   I3. 协议构建阶段的原地修改（删 reasoning_content 等）只允许发生在
//       本次 AttemptRequest 的独立副本上。
//
// 违反 I2 会导致「主源裁剪结果传给备用源」，这正是本次要消除的缺陷。
package app

// CloneJSONValue 深拷贝一个 JSON 形态的值
//
// 覆盖 map[string]any / []any / 基础类型 / nil。
// 其他类型（如 json.Number、自定义结构体）原样返回——它们在请求体里不出现，
// 且强行反射拷贝可能破坏类型或数值精度。
func CloneJSONValue(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case map[string]any:
		return CloneJSONMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = CloneJSONValue(e)
		}
		return out
	case []string:
		// 某些内部构造会放 []string（如 vision_models 展开），一并复制
		out := make([]string, len(t))
		copy(out, t)
		return out
	default:
		// 基础类型（string/bool/float64/int/...）不可变，直接返回
		return v
	}
}

// CloneJSONMap 深拷贝一个 map[string]any
//
// 与 auth_part2.go:120 的 copyMap 的区别：copyMap 只复制最外层键值，
// 嵌套的 map/slice 仍共享引用。本函数递归复制，因此对副本的任何原地修改
// 都不会影响源对象。
//
// 为什么不用 JSON 往返（marshal→unmarshal）：
//   - 往返会把 int 变成 float64、把大整数丢精度、把 nil 切片变成空切片，
//     并额外产生几十 MB 的临时分配（30 万字符的请求要序列化两次）。
//   - 递归拷贝是 O(n) 单遍，且保持原类型。
func CloneJSONMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = CloneJSONValue(v)
	}
	return out
}

// RawRequest 不可变的原始客户端请求快照
//
// 建立时机：chatPreflight 完成（协议归一、消息校验）之后、选源之前。
// 此后任何阶段都不得修改 Body —— 需要修改时先 CloneJSONMap。
//
// 为什么把 ClientModel 单独存：Body["model"] 会被选源阶段原地改写
//（chat_select.go 的 body["model"] = matched），必须留一份客户端原值。
type RawRequest struct {
	// Body 原始请求体（只读）
	Body map[string]any
	// ClientModel 客户端请求的模型名（Body["model"] 的初始值）
	ClientModel string
	// IsStream 是否流式
	IsStream bool
	// IsResponses 客户端是否用的 /v1/responses 协议
	IsResponses bool
}

// NewRawRequest 建立原始请求快照
//
// 会深拷贝传入的 body，因此调用方后续对 body 的修改不影响快照。
// 这样即使 chatSelectSource 原地改写 body["model"]，RawRequest 仍是干净的。
func NewRawRequest(body map[string]any, clientModel string, isStream, isResponses bool) *RawRequest {
	return &RawRequest{
		Body:        CloneJSONMap(body),
		ClientModel: clientModel,
		IsStream:    isStream,
		IsResponses: isResponses,
	}
}

// CloneBody 返回原始请求体的独立深拷贝
//
// 每次上游尝试都必须调用它取一份新副本，禁止复用上一次的结果。
func (r *RawRequest) CloneBody() map[string]any {
	if r == nil {
		return nil
	}
	return CloneJSONMap(r.Body)
}

// AttemptRequest 单次上游尝试的独立请求
//
// 生命周期：由 BuildAttemptRequest 创建 → 交给协议构建 → 发送 → 丢弃。
// 下次尝试（换密钥/换源/换模型/降级）必须重新构建，不得复用 Body。
type AttemptRequest struct {
	// SourceID 本次尝试的上游源 id
	SourceID int
	// Source 本次尝试的上游源行
	Source map[string]any
	// Identity 本次尝试的模型身份（见 model_identity_resolve.go）
	Identity ModelIdentity
	// Body 本次尝试的独立请求体（已做参数适配与上下文预算）
	Body map[string]any
	// AttemptNumber 第几次尝试（从 1 开始）
	AttemptNumber int
	// TrimApplied 本次尝试是否发生上下文裁剪
	TrimApplied bool
	// TrimmedCount 本次尝试裁掉的消息条数
	TrimmedCount int
	// Reject 非空表示本次尝试应直接拒绝（上下文无法安全处理等）
	Reject string
}
