// 入站协议适配器：OpenAI Responses API（/v1/responses）。
package adapters

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"aiapigo/internal/proto"
)

// OpenAIResponsesAdapter openai-responses 入站适配器
type OpenAIResponsesAdapter struct{}

// NewOpenAIResponsesAdapter 构造 openai-responses 入站适配器；不注册（由 registry 负责）
func NewOpenAIResponsesAdapter() *OpenAIResponsesAdapter { return &OpenAIResponsesAdapter{} }

// Protocol 返回规范协议名
func (a *OpenAIResponsesAdapter) Protocol() string { return "openai-responses" }

// responsesKnownFields body 内本适配器认识的顶层字段
var responsesKnownFields = map[string]bool{
	"model": true, "input": true, "instructions": true, "tools": true,
	"tool_choice": true, "max_output_tokens": true, "stream": true,
	"temperature": true, "top_p": true, "metadata": true, "store": true,
	"previous_response_id": true, "include": true, "reasoning": true,
}

// Parse 解析 Responses 请求：input 可为字符串或 item 数组，instructions 进 System
func (a *OpenAIResponsesAdapter) Parse(body map[string]any) (*proto.Request, error) {
	if body == nil {
		return nil, invalidErr("missing_body", "请求体为空")
	}
	model, err := requireModel(body)
	if err != nil {
		return nil, err
	}
	req := &proto.Request{Protocol: a.Protocol(), Model: model, Raw: shallowCopy(body), Stream: false}
	if b, ok := body["stream"].(bool); ok {
		req.Stream = b
	}
	if n, ok := asInt(body["max_output_tokens"]); ok {
		req.MaxTokens = &n
	}
	if v, ok := asFloat(body["temperature"]); ok {
		req.Temperature = &v
	}
	if v, ok := asFloat(body["top_p"]); ok {
		req.TopP = &v
	}
	if md := asMap(body["metadata"]); md != nil {
		req.Metadata = map[string]string{}
		for k, v := range md {
			req.Metadata[k] = asStr(v)
		}
	}
	if instr := strings.TrimSpace(asStr(body["instructions"])); instr != "" {
		req.System = []proto.ContentPart{{Type: proto.PartText, Text: instr}}
	}
	msgs, err := parseResponsesInput(body["input"])
	if err != nil {
		return nil, err
	}
	req.Messages = msgs
	if tools := parseResponsesTools(body["tools"]); len(tools) > 0 {
		req.Tools = tools
	}
	req.ToolChoice = parseOpenAIToolChoice(body["tool_choice"])
	req.Unknown = unknownFields(body, responsesKnownFields)
	if err := req.Validate(); err != nil {
		return nil, err
	}
	return req, nil
}

// parseResponsesInput 解析 input：字符串转为单条 user 消息；数组逐项解析
func parseResponsesInput(v any) ([]proto.Message, error) {
	switch in := v.(type) {
	case string:
		if in == "" {
			return nil, invalidErr("empty_message", "input 为空")
		}
		return []proto.Message{{Role: proto.RoleUser, Parts: []proto.ContentPart{{Type: proto.PartText, Text: in}}}}, nil
	case []any:
		var out []proto.Message
		for _, it := range in {
			m := asMap(it)
			if m == nil {
				continue
			}
			msg, err := parseResponsesItem(m)
			if err != nil {
				return nil, err
			}
			if msg != nil {
				out = append(out, *msg)
			}
		}
		if len(out) == 0 {
			return nil, invalidErr("empty_message", "input 为空")
		}
		return out, nil
	}
	return nil, invalidErr("empty_message", "input 缺失或类型不支持")
}

// parseResponsesItem 解析单个 input item：message / function_call / function_call_output
func parseResponsesItem(m map[string]any) (*proto.Message, error) {
	typ := asStr(m["type"])
	if typ == "" {
		typ = "message"
	}
	switch typ {
	case "message":
		role := proto.Role(asStr(m["role"]))
		if role == "" {
			role = proto.RoleUser
		}
		if !role.Valid() {
			return nil, invalidErr("invalid_role", "角色不合法")
		}
		parts, err := parseResponsesContent(m["content"])
		if err != nil {
			return nil, err
		}
		return &proto.Message{Role: role, Parts: parts}, nil
	case "function_call":
		call := &proto.ToolCall{ID: asStr(m["call_id"]), Name: asStr(m["name"]), Arguments: rawJSONText(strings.TrimSpace(asStr(m["arguments"])))}
		if call.ID == "" {
			call.ID = asStr(m["id"])
		}
		return &proto.Message{Role: proto.RoleAssistant, Parts: []proto.ContentPart{{Type: proto.PartToolCall, ToolCall: call}}}, nil
	case "function_call_output":
		res := &proto.ToolResult{CallID: asStr(m["call_id"])}
		parts, err := parseResponsesContent(m["output"])
		if err != nil {
			return nil, err
		}
		res.Content = parts
		return &proto.Message{Role: proto.RoleTool, Parts: []proto.ContentPart{{Type: proto.PartToolResult, ToolRes: res}}}, nil
	}
	return nil, nil
}

// rawJSONText 校验字符串为合法 JSON 后转为 RawMessage；空字符串返回 nil
func rawJSONText(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	if !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

// parseResponsesContent 解析 content 数组或字符串（input_text/input_image/text 等）
func parseResponsesContent(v any) ([]proto.ContentPart, error) {
	switch c := v.(type) {
	case string:
		return []proto.ContentPart{{Type: proto.PartText, Text: c}}, nil
	case []any:
		out := make([]proto.ContentPart, 0, len(c))
		for _, it := range c {
			p := asMap(it)
			if p == nil {
				continue
			}
			switch asStr(p["type"]) {
			case "input_text", "output_text", "text":
				out = append(out, proto.ContentPart{Type: proto.PartText, Text: asStr(p["text"])})
			case "input_image":
				out = append(out, proto.ContentPart{Type: proto.PartImage, Media: mediaFromURL(asStr(p["image_url"]), asStr(p["mime_type"]))})
			case "input_file":
				out = append(out, proto.ContentPart{Type: proto.PartFile, Media: &proto.MediaRef{
					URL: asStr(p["file_url"]), Data: asStr(p["file_data"]),
					Filename: asStr(p["filename"]), MIME: asStr(p["mime_type"]),
				}})
			}
		}
		return out, nil
	}
	return nil, invalidErr("invalid_part", "content 类型不支持")
}

// parseResponsesTools 解析 Responses tools（扁平 function 结构或嵌套 function 结构）
func parseResponsesTools(v any) []proto.ToolDef {
	items := asSlice(v)
	out := make([]proto.ToolDef, 0, len(items))
	for _, it := range items {
		m := asMap(it)
		if m == nil {
			continue
		}
		typ := asStr(m["type"])
		if typ != "" && typ != "function" {
			continue
		}
		fn := asMap(m["function"])
		if fn == nil {
			fn = m
		}
		name := asStr(fn["name"])
		if name == "" {
			continue
		}
		out = append(out, proto.ToolDef{Name: name, Description: asStr(fn["description"]), Schema: rawJSON(fn["parameters"])})
	}
	return out
}

// Encode 将统一 Response 编码为 Responses API 响应形状
func (a *OpenAIResponsesAdapter) Encode(resp *proto.Response, raw map[string]any) (map[string]any, error) {
	if resp == nil {
		return nil, errors.New("response 为空")
	}
	if raw != nil {
		if _, ok := raw["output"]; ok {
			return raw, nil
		}
		if nested := asMap(raw["response"]); nested != nil {
			if _, ok := nested["output"]; ok {
				return nested, nil
			}
		}
	}
	id := resp.ID
	if id == "" {
		id = "resp"
	}
	var output []any
	var text strings.Builder
	for _, ch := range resp.Choices {
		var content []any
		for _, p := range ch.Message.Parts {
			switch p.Type {
			case proto.PartText:
				text.WriteString(p.Text)
				content = append(content, map[string]any{"type": "output_text", "text": p.Text, "annotations": []any{}})
			case proto.PartToolCall:
				if p.ToolCall != nil {
					output = append(output, map[string]any{
						"id": "fc_" + p.ToolCall.ID, "type": "function_call",
						"call_id": p.ToolCall.ID, "name": p.ToolCall.Name,
						"arguments": string(p.ToolCall.Arguments),
					})
				}
			}
		}
		if len(content) > 0 {
			output = append(output, map[string]any{"type": "message", "id": "msg_" + id,
				"role": "assistant", "status": "completed", "content": content})
		}
	}
	return map[string]any{
		"id":                 id,
		"object":             "response",
		"model":              resp.Model,
		"status":             "completed",
		"output":             output,
		"output_text":        text.String(),
		"usage":              encodeResponsesUsage(resp.Usage),
		"incomplete_details": nil,
	}, nil
}

// encodeResponsesUsage 编码 Responses API usage（保留 Raw 字段）
func encodeResponsesUsage(u proto.Usage) map[string]any {
	out := map[string]any{}
	for k, v := range u.Raw {
		out[k] = v
	}
	out["input_tokens"] = u.InputTokens
	out["output_tokens"] = u.OutputTokens
	out["total_tokens"] = u.InputTokens + u.OutputTokens
	if u.ReasoningTokens > 0 {
		out["output_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}
	if u.CacheReadTokens > 0 {
		out["input_tokens_details"] = map[string]any{"cached_tokens": u.CacheReadTokens}
	}
	return out
}

// EncodeStream 输出 Responses SSE：response.created / output_text.delta / output_text.done / response.completed
func (a *OpenAIResponsesAdapter) EncodeStream(w io.Writer, flusher http.Flusher, frames <-chan proto.StreamFrame) error {
	if w == nil {
		return errors.New("writer 为空")
	}
	id, model, seq := "resp", "", 0
	var text strings.Builder
	emit := func(ev string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		seq++
		// 顶层 seq 字段用于客户端排序；事件名在 SSE event 行
		var m map[string]any
		if err := json.Unmarshal(b, &m); err == nil && m != nil {
			m["seq"] = seq
			if b, err = json.Marshal(m); err != nil {
				return err
			}
		}
		return WriteSSE(w, flusher, ev, string(b))
	}
	for f := range frames {
		switch f.Type {
		case proto.FrameStart, proto.FramePing:
			if seq > 0 {
				continue
			}
			if err := emit("response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": id, "model": model, "status": "in_progress"}}); err != nil {
				return err
			}
		case proto.FrameDelta:
			text.WriteString(f.Text)
			if err := emit("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "delta": f.Text}); err != nil {
				return err
			}
		case proto.FrameToolCallDelta:
			item := map[string]any{"type": "function_call", "id": "fc_" + f.ToolCallID, "call_id": f.ToolCallID, "name": f.ToolName, "arguments": f.ArgsDelta}
			if err := emit("response.output_item.done", map[string]any{"type": "response.output_item.done", "item": item}); err != nil {
				return err
			}
		case proto.FrameUsage:
			if f.Usage == nil {
				continue
			}
			if err := emit("response.usage", map[string]any{"type": "response.usage", "usage": encodeResponsesUsage(*f.Usage)}); err != nil {
				return err
			}
		case proto.FrameStop:
			status := "completed"
			if f.StopReason == proto.StopReasonLength {
				status = "incomplete"
			}
			completed := map[string]any{"id": id, "model": model, "status": status,
				"output": []any{map[string]any{"type": "message", "id": "msg_" + id, "role": "assistant", "status": "completed",
					"content": []any{map[string]any{"type": "output_text", "text": text.String(), "annotations": []any{}}}}}}
			if err := emit("response.completed", map[string]any{"type": "response.completed", "response": completed}); err != nil {
				return err
			}
		case proto.FrameError:
			_, body := a.EncodeError(f.Err)
			b, err := json.Marshal(body)
			if err != nil {
				return err
			}
			if err := WriteSSE(w, flusher, "response.failed", string(b)); err != nil {
				return err
			}
			return nil
		}
	}
	return nil
}

// EncodeError 按 openai-responses 形状输出错误
func (a *OpenAIResponsesAdapter) EncodeError(e *proto.Error) (int, map[string]any) {
	return e.ForClient(a.Protocol())
}
