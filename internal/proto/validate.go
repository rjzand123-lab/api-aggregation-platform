// 请求校验：角色/空消息/tool_call 与 tool_result 配对，以及能力不满足时明确报错。
package proto

// Validate 校验请求结构合法性；失败返回 *Error（Kind=invalid_request，Code 便于断言）
func (r *Request) Validate() error {
	if r == nil {
		return newInvalidError(CodeEmptyMessage, "请求为空")
	}
	if len(r.Messages) == 0 && len(r.System) == 0 {
		return newInvalidError(CodeEmptyMessage, "消息列表为空")
	}
	calls := map[string]bool{}
	for mi, m := range r.Messages {
		if !m.Role.Valid() {
			return newInvalidError(CodeInvalidRole, "消息角色不合法")
		}
		if len(m.Parts) == 0 && m.Refusal == "" && m.Name == "" {
			return newInvalidError(CodeEmptyMessage, "消息内容为空")
		}
		for _, p := range m.Parts {
			if err := validatePart(p, mi, calls); err != nil {
				return err
			}
		}
	}
	// 缺失配对的 tool_result：找到了 tool_call 但没有任何结果
	for id := range calls {
		if !hasToolResult(r, id) {
			return &Error{
				Kind: KindInvalidRequest, Code: CodeMissingToolResult,
				Message: "工具调用缺少对应的工具结果", HTTPStatus: 400,
			}
		}
	}
	return nil
}

// validatePart 校验单个片段：类型合法、tool_call 记录 ID、tool_result 必须能配到已出现的调用
func validatePart(p ContentPart, msgIdx int, calls map[string]bool) error {
	if !p.Type.Valid() {
		return newInvalidError(CodeInvalidPart, "内容片段类型不合法")
	}
	switch p.Type {
	case PartToolCall:
		if p.ToolCall == nil || p.ToolCall.ID == "" {
			return newInvalidError(CodeInvalidPart, "tool_call 缺少 ID")
		}
		if calls[p.ToolCall.ID] {
			return newInvalidError(CodeDuplicateToolCallID, "tool_call ID 重复")
		}
		calls[p.ToolCall.ID] = true
	case PartToolResult:
		if p.ToolRes == nil || p.ToolRes.CallID == "" {
			return newInvalidError(CodeInvalidPart, "tool_result 缺少 CallID")
		}
		if !calls[p.ToolRes.CallID] {
			return newInvalidError(CodeMissingToolCall, "工具结果没有对应的工具调用")
		}
	}
	return nil
}

// hasToolResult 请求里是否存在指定 CallID 的工具结果
func hasToolResult(r *Request, callID string) bool {
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if p.Type == PartToolResult && p.ToolRes != nil && p.ToolRes.CallID == callID {
				return true
			}
		}
	}
	return false
}

// newInvalidError 构造 invalid_request 类错误
func newInvalidError(code, msg string) *Error {
	return &Error{Kind: KindInvalidRequest, Code: code, Message: msg, HTTPStatus: 400}
}

// ValidateCapabilities 校验上游能力是否覆盖请求；不满足时返回 *Error（Kind=unsupported），不静默丢弃
func (r *Request) ValidateCapabilities(c Capability) error {
	if r == nil {
		return newInvalidError(CodeEmptyMessage, "请求为空")
	}
	if r.Stream && !c.Stream {
		return newUnsupportedError(CodeUnsupportedStream, "当前渠道不支持流式输出")
	}
	if len(r.Tools) > 0 && !c.Tools {
		return newUnsupportedError(CodeUnsupportedTools, "当前渠道不支持工具调用")
	}
	if !c.MultiModal && r.hasMultiModal() {
		return newUnsupportedError(CodeUnsupportedMultiModal, "当前渠道不支持多模态输入")
	}
	return nil
}

// hasMultiModal 请求是否包含 image/audio/video/file 片段
func (r *Request) hasMultiModal() bool {
	check := func(p ContentPart) bool {
		switch p.Type {
		case PartImage, PartAudio, PartVideo, PartFile:
			return true
		}
		return false
	}
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if check(p) {
				return true
			}
		}
	}
	for _, p := range r.System {
		if check(p) {
			return true
		}
	}
	return false
}

// newUnsupportedError 构造 unsupported 类错误（默认 501）
func newUnsupportedError(code, msg string) *Error {
	return &Error{Kind: KindUnsupported, Code: code, Message: msg, HTTPStatus: 501}
}
