// 请求不可变与深拷贝基础设施：RawRequest 保存客户端原始请求（建立后只读），
// 每次 AttemptRequest 的 Body 都由 RawRequest.Body 深拷贝派生，禁止以上一次产物为输入；
// CloneJSONMap 递归深拷贝 map/slice，避免原地删 reasoning_content 影响原对象。
// 详细决策记录已移入知识库与提交说明。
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

// CloneJSONMap 递归深拷贝 map[string]any，对副本的原地修改不影响源对象；
// 不用 JSON 往返以避免 int→float64 精度损失、nil 切片变化和额外序列化开销。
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

// RawRequest 不可变的原始客户端请求快照：建立于协议归一、选源之前，
// 之后需要修改时先 CloneJSONMap；ClientModel 单独保存客户端原值以防选源改写。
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
	// ProviderID 本次尝试的供应商 id（绑定或渠道归属）
	ProviderID int
	// BindingID 本次尝试命中的 model_alias_bindings.id（0=未命中）
	BindingID int64
	// UpstreamVersion 本次尝试的上游模型版本（可空）
	UpstreamVersion string
	// Source 本次尝试的上游源行
	Source map[string]any
	// Identity 本次尝试的模型身份（见 model_identity_resolve.go）
	Identity ModelIdentity
	// CapabilitySnapshotID 本次尝试引用的能力快照 id（0=未写/未命中）
	CapabilitySnapshotID int64
	// Body 本次尝试的独立请求体（已做参数适配与上下文预算）
	Body map[string]any
	// AttemptNumber 第几次尝试（从 1 开始）
	AttemptNumber int
	// TrimApplied 本次尝试是否发生上下文裁剪（由 TrimInfo 推导，保留旧字段）
	TrimApplied bool
	// TrimmedCount 本次尝试裁掉的消息条数（由 TrimInfo 推导，保留旧字段）
	TrimmedCount int
	// TrimInfo 本次裁剪的可追踪信息（未裁剪为 nil；阶段 5.4）
	TrimInfo *TrimInfo
	// Budget 本次上下文预算分解（诊断/日志用；阶段 5.3）
	Budget *ContextBudget
	// Reject 非空表示本次尝试应直接拒绝（上下文无法安全处理等）
	Reject string
}
