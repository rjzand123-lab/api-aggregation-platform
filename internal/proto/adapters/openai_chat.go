// 入站协议适配器：OpenAI Chat Completions（/v1/chat/completions）。
package adapters

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"aiapigo/internal/proto"
)

// OpenAIChatAdapter openai-chat 入站适配器（无状态，可并发）
type OpenAIChatAdapter struct{}

// NewOpenAIChatAdapter 构造 openai-chat 入站适配器；不注册（由 registry 负责）
func NewOpenAIChatAdapter() *OpenAIChatAdapter { return &OpenAIChatAdapter{} }

// Protocol 返回规范协议名
func (a *OpenAIChatAdapter) Protocol() string { return "openai-chat" }

// chatKnownFields body 内本适配器认识的顶层字段
var chatKnownFields = map[string]bool{
	"model": true, "messages": true, "tools": true, "tool_choice": true,
	"response_format": true, "max_tokens": true, "max_completion_tokens": true,
	"temperature": true, "top_p": true, "stop": true, "stream": true,
	"stream_options": true, "n": true, "user": true, "metadata": true,
	"frequency_penalty": true, "presence_penalty": true, "seed": true,
}

// ---- 入站解析（Parse / 消息 / 工具 / 多模态） ----

// Parse 解析 OpenAI 聊天请求为统一 Request（含 Raw 浅拷贝与 Unknown）
func (a *OpenAIChatAdapter) Parse(body map[string]any) (*proto.Request, error) {
	if body == nil {
		return nil, invalidErr("missing_body", "请求体为空")
	}
	model, err := requireModel(body)
	if err != nil {
		return nil, err
	}
	req := &proto.Request{Protocol: a.Protocol(), Model: model, Raw: shallowCopy(body)}
	if s, ok := asInt(body["max_completion_tokens"]); ok {
		req.MaxTokens = &s
	} else if s, ok := asInt(body["max_tokens"]); ok {
		req.MaxTokens = &s
	}
	if v, ok := asFloat(body["temperature"]); ok {
		req.Temperature = &v
	}
	if v, ok := asFloat(body["top_p"]); ok {
		req.TopP = &v
	}
	req.Stream, _ = body["stream"].(bool)
	req.Stop = parseStopField(body["stop"])
	if s := asStr(body["user"]); s != "" {
		req.Metadata = map[string]string{"user": s}
	}
	msgs, err := parseChatMessages(body["messages"])
	if err != nil {
		return nil, err
	}
	req.Messages = msgs
	if tools := parseOpenAITools(body["tools"]); len(tools) > 0 {
		req.Tools = tools
	}
	req.ToolChoice = parseOpenAIToolChoice(body["tool_choice"])
	if rf := parseOpenAIResponseFormat(body["response_format"]); rf != nil {
		req.ResponseFmt = rf
	}
	req.Unknown = unknownFields(body, chatKnownFields)
	if err := req.Validate(); err != nil {
		return nil, err
	}
	return req, nil
}

// parseStopField 解析 stop：字符串或字符串数组
func parseStopField(v any) []string {
	switch s := v.(type) {
	case string:
		if s == "" {
			return nil
		}
		return []string{s}
	case []any:
		return stringList(s)
	}
	return nil
}

// parseChatMessages 解析 messages 数组
func parseChatMessages(v any) ([]proto.Message, error) {
	items := asSlice(v)
	if len(items) == 0 {
		return nil, invalidErr("empty_message", "messages 为空")
	}
	out := make([]proto.Message, 0, len(items))
	for i, it := range items {
		m := asMap(it)
		if m == nil {
			return nil, invalidErr("invalid_message", "消息项不是对象")
		}
		msg, err := parseChatMessage(m)
		if err != nil {
			return nil, ierrf("第 %d 条消息无效: %v", i, err)
		}
		out = append(out, msg)
	}
	return out, nil
}

// parseChatMessage 解析单条消息：role/content/tool_calls/tool_call_id/name/refusal
func parseChatMessage(m map[string]any) (proto.Message, error) {
	role := proto.Role(asStr(m["role"]))
	if !role.Valid() {
		return proto.Message{}, invalidErr("invalid_role", "角色不合法")
	}
	msg := proto.Message{Role: role, Name: asStr(m["name"]), Refusal: asStr(m["refusal"])}
	parts, err := parseChatContent(m["content"])
	if err != nil {
		return proto.Message{}, err
	}
	msg.Parts = parts
	for _, tc := range asSlice(m["tool_calls"]) {
		call := parseChatToolCall(asMap(tc))
		if call == nil {
			continue
		}
		msg.Parts = append(msg.Parts, proto.ContentPart{Type: proto.PartToolCall, ToolCall: call})
	}
	// tool 角色消息携带 tool_call_id：补一个 ToolResult 片段以通过配对校验
	if role == proto.RoleTool {
		res := &proto.ToolResult{CallID: asStr(m["tool_call_id"])}
		for _, p := range msg.Parts {
			if p.Type == proto.PartText {
				res.Content = append(res.Content, p)
			}
		}
		msg.Parts = append(msg.Parts, proto.ContentPart{Type: proto.PartToolResult, ToolRes: res})
	}
	return msg, nil
}

// parseChatContent 解析 content：字符串、内容块数组或 nil
func parseChatContent(v any) ([]proto.ContentPart, error) {
	switch c := v.(type) {
	case nil:
		return nil, nil
	case string:
		if c == "" {
			return nil, nil
		}
		return []proto.ContentPart{{Type: proto.PartText, Text: c}}, nil
	case []any:
		return parseChatParts(c)
	}
	return nil, invalidErr("invalid_part", "content 类型不支持")
}

// parseChatParts 解析内容块数组（text/image_url/image/input_audio/file 等）
func parseChatParts(items []any) ([]proto.ContentPart, error) {
	out := make([]proto.ContentPart, 0, len(items))
	for _, it := range items {
		p := asMap(it)
		if p == nil {
			continue
		}
		typ := asStr(p["type"])
		switch typ {
		case "text", "input_text":
			out = append(out, proto.ContentPart{Type: proto.PartText, Text: asStr(p["text"])})
		case "image_url", "image":
			url, mime := extractChatImage(p)
			out = append(out, proto.ContentPart{Type: proto.PartImage, Media: mediaFromURL(url, mime)})
		case "input_audio", "audio":
			out = append(out, parseChatAudio(p))
		case "file":
			file := asMap(p["file"])
			url := mediaURL(mediaFromURL(asStr(file["file_id"]), asStr(file["mime_type"])))
			out = append(out, proto.ContentPart{Type: proto.PartFile, Media: &proto.MediaRef{URL: url, Filename: asStr(file["filename"]), MIME: asStr(file["mime_type"])}})
		case "refusal":
			out = append(out, proto.ContentPart{Type: proto.PartText, Text: asStr(p["refusal"])})
		}
	}
	return out, nil
}

// extractChatImage 从 image_url 块取出 URL 与 MIME（支持对象/字符串两种形态）
func extractChatImage(p map[string]any) (string, string) {
	switch iu := p["image_url"].(type) {
	case string:
		return iu, ""
	case map[string]any:
		return asStr(iu["url"]), asStr(iu["mime_type"])
	}
	return asStr(p["url"]), asStr(p["mime_type"])
}

// parseChatAudio 解析 input_audio 块为 audio 片段
func parseChatAudio(p map[string]any) proto.ContentPart {
	if a := asMap(p["input_audio"]); a != nil {
		p = a
	}
	mime := asStr(p["format"])
	if mime != "" && !strings.Contains(mime, "/") {
		mime = "audio/" + mime
	}
	return proto.ContentPart{Type: proto.PartAudio, Media: &proto.MediaRef{Data: asStr(p["data"]), URL: asStr(p["url"]), MIME: mime}}
}

// parseChatToolCall 解析 assistant.tool_calls 元素；Arguments 保留原始 JSON
func parseChatToolCall(m map[string]any) *proto.ToolCall {
	if m == nil {
		return nil
	}
	fn := asMap(m["function"])
	name := asStr(fn["name"])
	id := asStr(m["id"])
	if id == "" && name == "" {
		return nil
	}
	var args json.RawMessage
	switch v := fn["arguments"].(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			args = json.RawMessage(v)
		}
	case nil:
	default:
		args = rawJSON(v)
	}
	return &proto.ToolCall{ID: id, Name: name, Arguments: args}
}

// parseOpenAITools 解析 tools 数组（仅 function 类型）
func parseOpenAITools(v any) []proto.ToolDef {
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
		out = append(out, proto.ToolDef{
			Name: name, Description: asStr(fn["description"]),
			Schema: rawJSON(fn["parameters"]),
		})
	}
	return out
}

// parseOpenAIToolChoice 解析 tool_choice：字符串或 {"type":"function","function":{"name"}}
func parseOpenAIToolChoice(v any) *proto.ToolChoice {
	switch c := v.(type) {
	case string:
		switch c {
		case "auto", "none", "required":
			return &proto.ToolChoice{Mode: c}
		}
	case map[string]any:
		fn := asMap(c["function"])
		name := asStr(fn["name"])
		if name == "" {
			name = asStr(c["name"])
		}
		if name != "" {
			return &proto.ToolChoice{Mode: "named", Name: name}
		}
	}
	return nil
}

// parseOpenAIResponseFormat 解析 response_format：text/json_object/json_schema
func parseOpenAIResponseFormat(v any) *proto.ResponseFormat {
	m := asMap(v)
	if m == nil {
		return nil
	}
	rf := &proto.ResponseFormat{Type: asStr(m["type"])}
	if js := asMap(m["json_schema"]); js != nil {
		rf.Name = asStr(js["name"])
		rf.Schema = asMap(js["schema"])
		rf.Strict, _ = js["strict"].(bool)
	}
	if rf.Type == "" {
		return nil
	}
	return rf
}

// ---- 出站响应（Encode / 消息与 usage 编码） ----

// Encode 将统一 Response 编码为 OpenAI chat completion 形状
func (a *OpenAIChatAdapter) Encode(resp *proto.Response, raw map[string]any) (map[string]any, error) {
	if resp == nil {
		return nil, errors.New("response 为空")
	}
	if raw != nil {
		if _, hasData := raw["data"]; hasData {
			return raw, nil
		}
	}
	id := resp.ID
	if id == "" {
		id = "chatcmpl"
	}
	choices := make([]any, 0, len(resp.Choices))
	for i, ch := range resp.Choices {
		if ch.Index == 0 && i > 0 {
			ch.Index = i
		}
		choices = append(choices, map[string]any{
			"index":         ch.Index,
			"message":       encodeChatMessage(ch.Message),
			"finish_reason": chatFinishReason(ch, resp.StopReason),
		})
	}
	return map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": 0,
		"model":   resp.Model,
		"choices": choices,
		"usage":   encodeChatUsage(resp.Usage),
	}, nil
}

// encodeChatMessage 将内部 Message 编码为 OpenAI message（content 文本，tool_calls 数组）
func encodeChatMessage(m proto.Message) map[string]any {
	role := m.Role
	if role == "" {
		role = proto.RoleAssistant
	}
	out := map[string]any{"role": string(role)}
	var text strings.Builder
	var calls []any
	for _, p := range m.Parts {
		switch p.Type {
		case proto.PartText:
			text.WriteString(p.Text)
		case proto.PartToolCall:
			if p.ToolCall != nil {
				calls = append(calls, encodeChatToolCall(p.ToolCall))
			}
		}
	}
	if m.Refusal != "" {
		out["refusal"] = m.Refusal
	}
	if len(calls) > 0 {
		out["content"] = text.String()
		out["tool_calls"] = calls
	} else {
		out["content"] = text.String()
	}
	if m.Name != "" {
		out["name"] = m.Name
	}
	return out
}

// encodeChatToolCall 将 ToolCall 编码为 OpenAI tool_calls 元素（arguments 原样字符串）
func encodeChatToolCall(tc *proto.ToolCall) map[string]any {
	return map[string]any{
		"id":   tc.ID,
		"type": "function",
		"function": map[string]any{
			"name":      tc.Name,
			"arguments": string(tc.Arguments),
		},
	}
}

// chatStopReason 将内部 StopReason 映射为 OpenAI finish_reason
func chatStopReason(r proto.StopReason) string {
	switch r {
	case proto.StopReasonLength:
		return "length"
	case proto.StopReasonToolCall:
		return "tool_calls"
	case proto.StopReasonContentFilter:
		return "content_filter"
	case proto.StopReasonError:
		return "error"
	}
	return "stop"
}

// chatFinishReason 优先用 Choice.FinishReason，为空时由 StopReason 派生
func chatFinishReason(ch proto.Choice, r proto.StopReason) string {
	if ch.FinishReason != "" {
		return ch.FinishReason
	}
	return chatStopReason(r)
}

// encodeChatUsage 编码 usage；Usage.Raw 非空时保留原始字段并覆盖标准化计数
func encodeChatUsage(u proto.Usage) map[string]any {
	out := map[string]any{}
	for k, v := range u.Raw {
		out[k] = v
	}
	out["prompt_tokens"] = u.InputTokens
	out["completion_tokens"] = u.OutputTokens
	out["total_tokens"] = u.InputTokens + u.OutputTokens
	if u.ReasoningTokens > 0 {
		out["completion_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}
	if u.CacheReadTokens > 0 {
		out["prompt_tokens_details"] = map[string]any{"cached_tokens": u.CacheReadTokens}
	}
	return out
}

// ---- 流式编码（EncodeStream / EncodeError） ----

// EncodeStream 输出 OpenAI SSE：role delta、content delta、tool_calls delta、usage、finish_reason、[DONE]
func (a *OpenAIChatAdapter) EncodeStream(w io.Writer, flusher http.Flusher, frames <-chan proto.StreamFrame) error {
	if w == nil {
		return errors.New("writer 为空")
	}
	id, model := "chatcmpl", ""
	roleSent, finishSent := false, false
	emit := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return WriteSSE(w, flusher, "", string(b))
	}
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{"id": id, "object": "chat.completion.chunk", "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
	}
	sendRole := func() error {
		if roleSent {
			return nil
		}
		roleSent = true
		return emit(chunk(map[string]any{"role": "assistant", "content": ""}, nil))
	}
	for f := range frames {
		switch f.Type {
		case proto.FrameStart, proto.FramePing:
			if roleSent {
				continue
			}
			if err := sendRole(); err != nil {
				return err
			}
		case proto.FrameDelta:
			if err := sendRole(); err != nil {
				return err
			}
			if err := emit(chunk(map[string]any{"content": f.Text}, nil)); err != nil {
				return err
			}
		case proto.FrameToolCallDelta:
			if err := sendRole(); err != nil {
				return err
			}
			tc := map[string]any{"index": 0, "id": f.ToolCallID, "type": "function",
				"function": map[string]any{"name": f.ToolName, "arguments": f.ArgsDelta}}
			if err := emit(chunk(map[string]any{"tool_calls": []any{tc}}, nil)); err != nil {
				return err
			}
		case proto.FrameUsage:
			if f.Usage == nil {
				continue
			}
			if err := emit(map[string]any{"id": id, "object": "chat.completion.chunk", "model": model,
				"choices": []any{}, "usage": encodeChatUsage(*f.Usage)}); err != nil {
				return err
			}
		case proto.FrameStop:
			if err := emit(chunk(map[string]any{}, chatStopReason(f.StopReason))); err != nil {
				return err
			}
			finishSent = true
		case proto.FrameError:
			_, body := a.EncodeError(f.Err)
			b, err := json.Marshal(body)
			if err != nil {
				return err
			}
			if err := WriteSSE(w, flusher, "", string(b)); err != nil {
				return err
			}
			return nil
		}
	}
	if !finishSent {
		// 流未收到 stop 帧时补 finish_reason=stop，避免客户端挂起
		if err := emit(chunk(map[string]any{}, "stop")); err != nil {
			return err
		}
	}
	return WriteSSE(w, flusher, "", "[DONE]")
}

// EncodeError 按 openai-chat 形状输出错误
func (a *OpenAIChatAdapter) EncodeError(e *proto.Error) (int, map[string]any) {
	return e.ForClient(a.Protocol())
}
