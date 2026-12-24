// 请求校验与能力校验用例。
package proto

import (
	"errors"
	"testing"
)

func toolCall(id, name string) ContentPart {
	return ContentPart{Type: PartToolCall, ToolCall: &ToolCall{ID: id, Name: name, Arguments: []byte(`{}`)}}
}

func toolResult(id string) ContentPart {
	return ContentPart{Type: PartToolResult, ToolRes: &ToolResult{CallID: id}}
}

func textPart(s string) ContentPart { return ContentPart{Type: PartText, Text: s} }

func TestValidateToolCallPairing(t *testing.T) {
	req := &Request{
		Protocol: "openai-chat",
		Model:    "m",
		Messages: []Message{
			{Role: RoleAssistant, Parts: []ContentPart{toolCall("call_1", "get_weather")}},
			{Role: RoleTool, Parts: []ContentPart{toolResult("call_1")}},
		},
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("配对完整仍报错: %v", err)
	}

	// 多个并行工具调用与结果一一对应也应通过
	req2 := &Request{Messages: []Message{
		{Role: RoleAssistant, Parts: []ContentPart{toolCall("a", "f"), toolCall("b", "g")}},
		{Role: RoleTool, Parts: []ContentPart{toolResult("a"), toolResult("b")}},
	}}
	if err := req2.Validate(); err != nil {
		t.Fatalf("并行工具调用配对失败: %v", err)
	}
}

func TestValidateToolCallMissingResult(t *testing.T) {
	req := &Request{Messages: []Message{
		{Role: RoleAssistant, Parts: []ContentPart{toolCall("call_1", "get_weather")}},
		{Role: RoleUser, Parts: []ContentPart{textPart("hi")}},
	}}
	err := req.Validate()
	if err == nil {
		t.Fatal("缺少 tool_result 应报错")
	}
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("错误类型应为 *Error: %T", err)
	}
	if pe.Kind != KindInvalidRequest || pe.Code != CodeMissingToolResult {
		t.Fatalf("Kind/Code 不符: %s/%s", pe.Kind, pe.Code)
	}
}

func TestValidateToolResultMissingCall(t *testing.T) {
	req := &Request{Messages: []Message{
		{Role: RoleTool, Parts: []ContentPart{toolResult("call_x")}},
	}}
	err := req.Validate()
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("缺少 tool_call 应返回 *Error: %T", err)
	}
	if pe.Kind != KindInvalidRequest || pe.Code != CodeMissingToolCall {
		t.Fatalf("Kind/Code 不符: %s/%s", pe.Kind, pe.Code)
	}
}

func TestValidateMiscErrors(t *testing.T) {
	// 空消息
	if err := (&Request{}).Validate(); err == nil {
		t.Fatal("空请求应报错")
	}
	// 非法角色
	req := &Request{Messages: []Message{{Role: "bogus", Parts: []ContentPart{textPart("x")}}}}
	var pe *Error
	if err := req.Validate(); !errors.As(err, &pe) || pe.Code != CodeInvalidRole {
		t.Fatalf("非法角色应报 invalid_role: %v", err)
	}
	// 空消息段
	req2 := &Request{Messages: []Message{{Role: RoleUser}}}
	pe = nil
	if err := req2.Validate(); !errors.As(err, &pe) || pe.Code != CodeEmptyMessage {
		t.Fatalf("空消息段应报 empty_message: %v", err)
	}
	// 重复 tool_call ID
	req3 := &Request{Messages: []Message{
		{Role: RoleAssistant, Parts: []ContentPart{toolCall("x", "f"), toolCall("x", "f")}},
		{Role: RoleTool, Parts: []ContentPart{toolResult("x")}},
	}}
	pe = nil
	if err := req3.Validate(); !errors.As(err, &pe) || pe.Code != CodeDuplicateToolCallID {
		t.Fatalf("重复 ID 应报 duplicate_tool_call_id: %v", err)
	}
}

func TestValidateUnknownFieldsPreserved(t *testing.T) {
	req := &Request{
		Protocol: "openai-chat",
		Model:    "m",
		Messages: []Message{{Role: RoleUser, Parts: []ContentPart{textPart("hi")}}},
		Unknown:  map[string]any{"x_custom": "keep", "response_format_v2": map[string]any{"k": 1}},
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("带 Unknown 的合法请求不应失败: %v", err)
	}
	if req.Unknown["x_custom"] != "keep" {
		t.Fatal("Validate 不应改动 Unknown 字段")
	}
	if len(req.Unknown) != 2 {
		t.Fatalf("Unknown 长度=%d 期望 2", len(req.Unknown))
	}
}

func TestValidateUnsupportedCapabilityRejected(t *testing.T) {
	req := &Request{Messages: []Message{{Role: RoleUser, Parts: []ContentPart{textPart("hi")}}}}

	// 多模态：能力关闭时应明确拒绝
	mm := &Request{Messages: []Message{{Role: RoleUser, Parts: []ContentPart{
		{Type: PartImage, Media: &MediaRef{URL: "https://example.com/a.png"}},
	}}}}
	var pe *Error
	if err := mm.ValidateCapabilities(Capability{RequestSide: true, Stream: true, Tools: true, MultiModal: false}); !errors.As(err, &pe) || pe.Kind != KindUnsupported || pe.Code != CodeUnsupportedMultiModal {
		t.Fatalf("多模态能力不足应返回 unsupported/unsupported_multimodal: %v", err)
	}
	if err := mm.ValidateCapabilities(Capability{RequestSide: true, Stream: true, Tools: true, MultiModal: true}); err != nil {
		t.Fatalf("多模态能力满足不应报错: %v", err)
	}

	// 工具：能力关闭时拒绝
	tools := &Request{Messages: req.Messages, Tools: []ToolDef{{Name: "f", Schema: []byte(`{}`)}}}
	pe = nil
	if err := tools.ValidateCapabilities(Capability{RequestSide: true, Stream: true, MultiModal: true}); !errors.As(err, &pe) || pe.Code != CodeUnsupportedTools {
		t.Fatalf("工具能力不足应返回 unsupported_tools: %v", err)
	}

	// 流式：能力关闭时拒绝
	stream := &Request{Messages: req.Messages, Stream: true}
	pe = nil
	if err := stream.ValidateCapabilities(Capability{RequestSide: true, Tools: true, MultiModal: true}); !errors.As(err, &pe) || pe.Code != CodeUnsupportedStream {
		t.Fatalf("流式能力不足应返回 unsupported_stream: %v", err)
	}

	// 全能力满足
	if err := req.ValidateCapabilities(Capability{RequestSide: true, Stream: true, Tools: true, MultiModal: true}); err != nil {
		t.Fatalf("能力满足不应报错: %v", err)
	}
}
