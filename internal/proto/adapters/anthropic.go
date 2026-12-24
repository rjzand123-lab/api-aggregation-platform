// 入站协议适配器：Anthropic Messages（/v1/messages）。
package adapters

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"aiapigo/internal/proto"
)

// AnthropicAdapter anthropic-messages 入站适配器
type AnthropicAdapter struct{}

// NewAnthropicAdapter 构造 anthropic-messages 入站适配器；不注册（由 registry 负责）
func NewAnthropicAdapter() *AnthropicAdapter { return &AnthropicAdapter{} }

// Protocol 返回规范协议名
func (a *AnthropicAdapter) Protocol() string { return "anthropic-messages" }

// anthropicKnownFields body 内本适配器认识的顶层字段
var anthropicKnownFields = map[string]bool{
	"model": true, "system": true, "messages": true, "tools": true,
	"tool_choice": true, "max_tokens": true, "temperature": true, "top_p": true,
	"top_k": true, "stop_sequences": true, "stream": true, "metadata": true,
	"thinking": true, "service_tier": true,
}

// ---- 入站解析（Parse / 消息 / 工具） ----

// Parse 解析 Anthropic Messages 请求
func (a *AnthropicAdapter) Parse(body map[string]any) (*proto.Request, error) {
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
	if n, ok := asInt(body["max_tokens"]); ok {
		req.MaxTokens = &n
	}
	if v, ok := asFloat(body["temperature"]); ok {
		req.Temperature = &v
	}
	if v, ok := asFloat(body["top_p"]); ok {
		req.TopP = &v
	}
	req.Stop = stringList(body["stop_sequences"])
	system, err := parseAnthropicSystem(body["system"])
	if err != nil {
		return nil, err
	}
	req.System = system
	msgs, err := parseAnthropicMessages(body["messages"])
	if err != nil {
		return nil, err
	}
	req.Messages = msgs
	if tools := parseAnthropicTools(body["tools"]); len(tools) > 0 {
		req.Tools = tools
	}
	req.ToolChoice = parseAnthropicToolChoice(body["tool_choice"])
	req.Unknown = unknownFields(body, anthropicKnownFields)
	if err := req.Validate(); err != nil {
		return nil, err
	}
	return req, nil
}

// parseAnthropicSystem 解析 system：字符串或 text 块数组
func parseAnthropicSystem(v any) ([]proto.ContentPart, error) {
	switch s := v.(type) {
	case nil:
		return nil, nil
	case string:
		if s == "" {
			return nil, nil
		}
		return []proto.ContentPart{{Type: proto.PartText, Text: s}}, nil
	case []any:
		out := make([]proto.ContentPart, 0, len(s))
		for _, it := range s {
			m := asMap(it)
			if m == nil {
				continue
			}
			out = append(out, proto.ContentPart{Type: proto.PartText, Text: asStr(m["text"])})
		}
		return out, nil
	}
	return nil, invalidErr("invalid_part", "system 类型不支持")
}

// parseAnthropicMessages 解析 messages 数组
func parseAnthropicMessages(v any) ([]proto.Message, error) {
	items := asSlice(v)
	if len(items) == 0 {
		return nil, invalidErr("empty_message", "messages 为空")
	}
	out := make([]proto.Message, 0, len(items))
	for i, it := range items {
		m := asMap(it)
		if m == nil {
			return nil, ierrf("第 %d 条消息不是对象", i)
		}
		role := proto.Role(asStr(m["role"]))
		if !role.Valid() || role == proto.RoleSystem || role == proto.RoleDeveloper {
			return nil, invalidErr("invalid_role", "消息角色不合法")
		}
		parts, err := parseAnthropicContent(m["content"])
		if err != nil {
			return nil, err
		}
		out = append(out, proto.Message{Role: role, Parts: parts})
	}
	return out, nil
}

// parseAnthropicContent 解析 content：字符串或 block 数组
func parseAnthropicContent(v any) ([]proto.ContentPart, error) {
	if s, ok := v.(string); ok {
		if s == "" {
			return nil, nil
		}
		return []proto.ContentPart{{Type: proto.PartText, Text: s}}, nil
	}
	items := asSlice(v)
	out := make([]proto.ContentPart, 0, len(items))
	for _, it := range items {
		b := asMap(it)
		if b == nil {
			continue
		}
		switch asStr(b["type"]) {
		case "text":
			out = append(out, proto.ContentPart{Type: proto.PartText, Text: asStr(b["text"])})
		case "image":
			src := asMap(b["source"])
			out = append(out, proto.ContentPart{Type: proto.PartImage, Media: anthropicMedia(src)})
		case "tool_use":
			out = append(out, proto.ContentPart{Type: proto.PartToolCall, ToolCall: &proto.ToolCall{
				ID: asStr(b["id"]), Name: asStr(b["name"]), Arguments: rawJSON(b["input"])}})
		case "tool_result":
			content, err := parseAnthropicContent(b["content"])
			if err != nil {
				return nil, err
			}
			isErr, _ := b["is_error"].(bool)
			out = append(out, proto.ContentPart{Type: proto.PartToolResult, ToolRes: &proto.ToolResult{
				CallID: asStr(b["tool_use_id"]), Content: content, IsError: isErr}})
		case "thinking":
			out = append(out, proto.ContentPart{Type: proto.PartThinking, Thinking: asStr(b["thinking"])})
		}
	}
	return out, nil
}

// anthropicMedia 将 source（base64/image/url）转为 MediaRef
func anthropicMedia(src map[string]any) *proto.MediaRef {
	if src == nil {
		return nil
	}
	switch asStr(src["type"]) {
	case "base64":
		return &proto.MediaRef{Data: asStr(src["data"]), MIME: asStr(src["media_type"])}
	default:
		return &proto.MediaRef{URL: asStr(src["url"]), MIME: asStr(src["media_type"])}
	}
}

// parseAnthropicTools 解析 Anthropic tools（name/description/input_schema）
func parseAnthropicTools(v any) []proto.ToolDef {
	items := asSlice(v)
	out := make([]proto.ToolDef, 0, len(items))
	for _, it := range items {
		m := asMap(it)
		if m == nil {
			continue
		}
		name := asStr(m["name"])
		if name == "" {
			continue
		}
		out = append(out, proto.ToolDef{Name: name, Description: asStr(m["description"]), Schema: rawJSON(m["input_schema"])})
	}
	return out
}

// parseAnthropicToolChoice 解析 tool_choice：auto/any/tool
func parseAnthropicToolChoice(v any) *proto.ToolChoice {
	m := asMap(v)
	if m == nil {
		if s, ok := v.(string); ok {
			return &proto.ToolChoice{Mode: s}
		}
		return nil
	}
	switch asStr(m["type"]) {
	case "auto":
		return &proto.ToolChoice{Mode: "auto"}
	case "any":
		return &proto.ToolChoice{Mode: "required"}
	case "tool":
		return &proto.ToolChoice{Mode: "named", Name: asStr(m["name"])}
	case "none":
		return &proto.ToolChoice{Mode: "none"}
	}
	return nil
}

// ---- 出站响应（Encode / 内容块 / usage） ----

// Encode 将统一 Response 编码为 Anthropic message 形状
func (a *AnthropicAdapter) Encode(resp *proto.Response, raw map[string]any) (map[string]any, error) {
	if resp == nil {
		return nil, errors.New("response 为空")
	}
	if raw != nil {
		if _, ok := raw["content"]; ok {
			return raw, nil
		}
		if nested := asMap(raw["response"]); nested != nil {
			if _, ok := nested["content"]; ok {
				return nested, nil
			}
		}
	}
	stop := anthropicStopReason(resp.StopReason)
	if hasToolUse(resp) && (stop == "end_turn") {
		stop = "tool_use"
	}
	return map[string]any{
		"id":          firstNonEmpty(resp.ID, "msg"),
		"type":        "message",
		"role":        "assistant",
		"model":       resp.Model,
		"content":     encodeAnthropicBlocks(resp),
		"stop_reason": stop,
		"usage":       encodeAnthropicUsage(resp.Usage),
	}, nil
}

// encodeAnthropicBlocks 将 Response 的文本与工具调用编码为 Anthropic content blocks
func encodeAnthropicBlocks(resp *proto.Response) []any {
	blocks := make([]any, 0)
	for _, ch := range resp.Choices {
		for _, p := range ch.Message.Parts {
			switch p.Type {
			case proto.PartText:
				blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
			case proto.PartToolCall:
				if p.ToolCall != nil {
					blocks = append(blocks, map[string]any{
						"type": "tool_use", "id": p.ToolCall.ID, "name": p.ToolCall.Name,
						"input": anthropicToolInput(p.ToolCall.Arguments),
					})
				}
			case proto.PartThinking:
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": p.Thinking})
			}
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": ""})
	}
	return blocks
}

// hasToolUse 报告响应中是否存在工具调用块
func hasToolUse(resp *proto.Response) bool {
	for _, ch := range resp.Choices {
		for _, p := range ch.Message.Parts {
			if p.Type == proto.PartToolCall && p.ToolCall != nil {
				return true
			}
		}
	}
	return false
}

// anthropicToolInput 将原始 JSON 参数解析为对象供 input 字段使用
func anthropicToolInput(raw json.RawMessage) any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return map[string]any{}
	}
	if v == nil {
		return map[string]any{}
	}
	return v
}

// anthropicStopReason 将内部 StopReason 映射为 Anthropic stop_reason
func anthropicStopReason(r proto.StopReason) string {
	switch r {
	case proto.StopReasonLength:
		return "max_tokens"
	case proto.StopReasonToolCall:
		return "tool_use"
	case proto.StopReasonStop:
		return "end_turn"
	case proto.StopReasonContentFilter:
		return "refusal"
	case proto.StopReasonError:
		return "end_turn"
	}
	return "end_turn"
}

// encodeAnthropicUsage 编码 Anthropic usage（保留 Raw 字段，cache 字段非零时输出）
func encodeAnthropicUsage(u proto.Usage) map[string]any {
	out := map[string]any{}
	for k, v := range u.Raw {
		out[k] = v
	}
	out["input_tokens"] = u.InputTokens
	out["output_tokens"] = u.OutputTokens
	if u.CacheReadTokens > 0 {
		out["cache_read_input_tokens"] = u.CacheReadTokens
	}
	if u.CacheWriteTokens > 0 {
		out["cache_creation_input_tokens"] = u.CacheWriteTokens
	}
	return out
}

// ---- 流式编码（EncodeStream / EncodeError） ----

// EncodeStream 输出 Anthropic SSE：message_start / content_block_start / delta / stop / message_delta / message_stop
func (a *AnthropicAdapter) EncodeStream(w io.Writer, flusher http.Flusher, frames <-chan proto.StreamFrame) error {
	if w == nil {
		return errors.New("writer 为空")
	}
	id, model, blockIdx, started, stopped := "msg", "", 0, false, false
	usage, blockOpen := proto.Usage{}, false
	send := func(ev string, v map[string]any) error {
		v["type"] = ev
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return WriteSSE(w, flusher, ev, string(b))
	}
	start := func() error {
		if started {
			return nil
		}
		started = true
		return send("message_start", map[string]any{"message": map[string]any{
			"id": id, "type": "message", "role": "assistant", "model": model,
			"content": []any{}, "stop_reason": nil,
			"usage": map[string]any{"input_tokens": 0, "output_tokens": 0}}})
	}
	closeBlock := func() error {
		blockOpen = false
		err := send("content_block_stop", map[string]any{"index": blockIdx})
		blockIdx++
		return err
	}

	startBlock := func(typ string, extra map[string]any) error {
		if blockOpen {
			if err := closeBlock(); err != nil {
				return err
			}
		}
		if err := start(); err != nil {
			return err
		}
		blockOpen = true
		cb := map[string]any{"type": typ}
		if typ == "text" {
			cb["text"] = ""
		} else {
			cb["id"] = firstNonEmpty(asStr(extra["id"]), "toolu")
			cb["name"] = asStr(extra["name"])
			cb["input"] = map[string]any{}
		}
		return send("content_block_start", map[string]any{"index": blockIdx, "content_block": cb})
	}
	for f := range frames {
		switch f.Type {
		case proto.FrameStart:
			if err := start(); err != nil {
				return err
			}
		case proto.FramePing:
			continue
		case proto.FrameDelta:
			if err := startBlock("text", nil); err != nil {
				return err
			}
			if err := send("content_block_delta", map[string]any{"index": blockIdx,
				"delta": map[string]any{"type": "text_delta", "text": f.Text}}); err != nil {
				return err
			}
		case proto.FrameThinkingDelta:
			if err := startBlock("thinking", nil); err != nil {
				return err
			}
			if err := send("content_block_delta", map[string]any{"index": blockIdx,
				"delta": map[string]any{"type": "thinking_delta", "thinking": f.Text}}); err != nil {
				return err
			}
			if err := closeBlock(); err != nil {
				return err
			}
		case proto.FrameToolCallDelta:
			if err := startBlock("tool_use", map[string]any{"id": f.ToolCallID, "name": f.ToolName}); err != nil {
				return err
			}
			if err := send("content_block_delta", map[string]any{"index": blockIdx,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": f.ArgsDelta}}); err != nil {
				return err
			}
			if err := closeBlock(); err != nil {
				return err
			}
		case proto.FrameUsage:
			if f.Usage != nil {
				usage = *f.Usage
			}
		case proto.FrameStop:
			if !started {
				if err := startBlock("text", nil); err != nil {
					return err
				}
			}
			if blockOpen {
				if err := closeBlock(); err != nil {
					return err
				}
			}
			stop := anthropicStopReason(f.StopReason)
			if err := send("message_delta", map[string]any{
				"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
				"usage": encodeAnthropicUsage(usage)}); err != nil {
				return err
			}
			if err := send("message_stop", map[string]any{}); err != nil {
				return err
			}
			stopped = true
		case proto.FrameError:
			_, body := a.EncodeError(f.Err)
			detail := asMap(body["error"])
			errType := firstNonEmpty(asStr(detail["type"]), string(proto.KindInternal))
			msg := firstNonEmpty(asStr(detail["message"]), "stream error")
			return send("error", map[string]any{"error": map[string]any{"type": errType, "message": msg}})
		}
	}
	if !stopped {
		if !started {
			if err := startBlock("text", nil); err != nil {
				return err
			}
		}
		if blockOpen {
			if err := closeBlock(); err != nil {
				return err
			}
		}
		if err := send("message_delta", map[string]any{
			"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
			"usage": encodeAnthropicUsage(usage)}); err != nil {
			return err
		}
		return send("message_stop", map[string]any{})
	}
	return nil
}

// EncodeError 按 anthropic-messages 形状输出错误
func (a *AnthropicAdapter) EncodeError(e *proto.Error) (int, map[string]any) {
	return e.ForClient(a.Protocol())
}

// firstNonEmpty 返回第一个非空字符串
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
