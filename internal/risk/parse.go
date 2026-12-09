// 请求解析：把 chat/Responses/Anthropic 常见内容归一为带来源的文本段。
// 解析只读取内存 map；不下载 file_id、不请求 URL、不执行解码后的任何内容。
package risk

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ParseBody 解析已由协议层解码的请求体。protocol 仅用于审计，不改变安全语义。
// 对未知 content type 记录 Unsupported；对形状错误记录 Issue，绝不静默丢弃。
func ParseBody(body map[string]any, protocol string) *Request {
	r := &Request{Protocol: protocol, UserMessages: map[int]bool{}}
	if body == nil {
		r.Issues = append(r.Issues, Issue{Path: "$", Kind: "nil_body", Reason: "请求体为空"})
		return r
	}
	if raw, ok := body["messages"]; ok {
		msgs, ok := raw.([]any)
		if !ok {
			r.Issues = append(r.Issues, Issue{Path: "$.messages", Kind: "invalid_messages", Reason: "messages 不是数组"})
		} else {
			r.MessageCount = len(msgs)
			for i, rawMsg := range msgs {
				m, ok := rawMsg.(map[string]any)
				if !ok {
					r.Issues = append(r.Issues, Issue{Path: fmt.Sprintf("$.messages[%d]", i), Kind: "invalid_message", Reason: "消息不是对象"})
					continue
				}
				if role, _ := m["role"].(string); role == "user" {
					r.UserMessages[i] = true
				}
				parseMessage(r, m, i)
			}
		}
	}
	parseTopLevelInput(r, body["input"])
	parseTools(r, body["tools"], "tools")
	parseTools(r, body["functions"], "functions")
	if sys, ok := body["system"]; ok {
		parseValue(r, sys, parseCtx{path: "$.system", role: "system", source: SourceSystem, message: -1})
	}
	return r
}

type parseCtx struct {
	path    string
	role    string
	source  Source
	message int
}

func parseMessage(r *Request, m map[string]any, idx int) {
	role, _ := m["role"].(string)
	if role == "" {
		r.Issues = append(r.Issues, Issue{Path: fmt.Sprintf("$.messages[%d].role", idx), Kind: "missing_role", Reason: "消息缺少角色"})
	}
	ctx := parseCtx{path: fmt.Sprintf("$.messages[%d]", idx), role: role, source: SourceMessage, message: idx}
	switch role {
	case "system", "developer":
		ctx.source = SourceSystem
	case "tool", "function":
		ctx.source = SourceToolResult
	}
	if content, ok := m["content"]; ok {
		ctx.path += ".content"
		parseValue(r, content, ctx)
	}
	if calls, ok := m["tool_calls"]; ok {
		parseToolCalls(r, calls, ctx.path)
	}
	if call, ok := m["function_call"]; ok {
		parseToolCall(r, call, ctx.path+".function_call")
	}
}

func parseValue(r *Request, value any, ctx parseCtx) {
	switch v := value.(type) {
	case string:
		addText(r, ctx, "text", v)
	case nil:
		return
	case []any:
		for i, item := range v {
			parseValue(r, item, childCtx(ctx, fmt.Sprintf("[%d]", i)))
		}
	case map[string]any:
		parseBlock(r, v, ctx)
	default:
		r.Issues = append(r.Issues, Issue{Path: ctx.path, Kind: "invalid_content", Reason: "内容块不是字符串、对象或数组"})
	}
}

func childCtx(ctx parseCtx, suffix string) parseCtx {
	ctx.path += suffix
	return ctx
}

func addText(r *Request, ctx parseCtx, typ, text string) {
	if text == "" {
		return
	}
	r.Segments = append(r.Segments, Segment{
		Index: len(r.Segments), MessageIndex: ctx.message, Role: ctx.role,
		Source: ctx.source, ContentType: typ, Path: ctx.path, Text: text,
	})
}

func unsupported(r *Request, ctx parseCtx, kind, reason string) {
	r.Unsupported = append(r.Unsupported, Issue{Path: ctx.path, Kind: kind, Reason: reason})
}

// parseBlock 识别协议文本块、工具调用、文件与图片。未知类型显式上报。
func parseBlock(r *Request, block map[string]any, ctx parseCtx) {
	typ, _ := block["type"].(string)
	if typ == "" {
		// Anthropic tool_use 的 input 等对象没有 type 时按结构化 JSON 处理。
		if raw, err := json.Marshal(block); err == nil {
			addText(r, ctx, "json", string(raw))
			return
		}
	}
	switch typ {
	case "text", "input_text", "output_text", "text_delta", "thinking", "reasoning", "reasoning_text":
		if text, ok := block["text"].(string); ok {
			addText(r, ctx, typ, text)
		} else if thinking, ok := block["thinking"].(string); ok {
			addText(r, ctx, typ, thinking)
		} else {
			r.Issues = append(r.Issues, Issue{Path: ctx.path, Kind: "missing_text", Reason: typ + " 块没有文本"})
		}
	case "image_url", "input_image", "image":
		unsupported(r, ctx, "image_text", "图片中的文字未做 OCR")
	case "audio", "input_audio", "audio_url":
		unsupported(r, ctx, "audio", "音频内容未转写")
	case "video", "input_video", "video_url":
		unsupported(r, ctx, "video", "视频内容未分析")
	case "file", "input_file", "document":
		parseFile(r, block, ctx)
	case "tool_use", "tool_call", "function_call":
		parseToolCall(r, block, ctx.path)
	case "tool_result":
		next := ctx
		next.source = SourceToolResult
		if content, ok := block["content"]; ok {
			parseValue(r, content, childCtx(next, ".content"))
		}
	default:
		// 没有 type 的普通对象可能是 content parts 的映射；只提取已知文本字段，
		// 对完全未知的块报错，避免新协议字段成为绕过通道。
		found := false
		for _, key := range []string{"text", "content", "arguments", "input"} {
			if value, ok := block[key]; ok {
				parseValue(r, value, childCtx(ctx, "."+key))
				found = true
			}
		}
		if !found {
			unsupported(r, ctx, "unknown_block", "未识别的内容类型: "+typ)
		}
	}
}

// parseTopLevelInput 覆盖 Responses 原始 input（若协议转换前在最终入口出现）。
func parseTopLevelInput(r *Request, input any) {
	if input == nil {
		return
	}
	ctx := parseCtx{path: "$.input", role: "user", source: SourceMessage, message: -1}
	switch v := input.(type) {
	case string:
		addText(r, ctx, "input_text", v)
	case []any:
		for i, item := range v {
			if m, ok := item.(map[string]any); ok {
				role, _ := m["role"].(string)
				if role == "" {
					role = "user"
				}
				c := ctx
				c.path = fmt.Sprintf("$.input[%d]", i)
				c.role = role
				c.message = i
				if content, ok := m["content"]; ok {
					parseValue(r, content, childCtx(c, ".content"))
				} else {
					parseValue(r, item, c)
				}
				continue
			}
			parseValue(r, item, childCtx(ctx, fmt.Sprintf("[%d]", i)))
		}
	default:
		r.Issues = append(r.Issues, Issue{Path: "$.input", Kind: "invalid_input", Reason: "input 形状不受支持"})
	}
}

// LooksLikeChatBody 供协议适配测试确认是否存在 messages。
func LooksLikeChatBody(body map[string]any) bool {
	if body == nil {
		return false
	}
	_, ok := body["messages"]
	return ok || strings.TrimSpace(fmt.Sprint(body["input"])) != "<nil>"
}
