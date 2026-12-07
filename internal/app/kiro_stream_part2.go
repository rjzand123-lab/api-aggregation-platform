// ⚠ 待删（2026-12-07，审查 06 🔴4 处理方式 A「明确不支持」）：本文件的响应侧
// 转换器目前**全仓零调用方**，因为 proto=kiro 的源已在选源阶段被跳过、
// 入口返回 501（见 response_proto.go 的 ResponseSideUnsupported）。
// 保留仅为将来真实现响应侧转换时复用；统一清理由负责人处理，勿单独删除。
//
// 本文件由 kiro_stream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
	"time"
)

// Feed 喂入一块上游数据，返回要输出的 SSE 文本
//
// streamErr 非空表示解析失败（调用方应终止并上报），避免按错误长度无限等待。
func (c *KiroStreamConverter) Feed(chunk []byte) (out string, streamErr string) {
	c.buf = append(c.buf, chunk...)
	out = ""
	off := 0
	for {
		ok, frame, reason := KiroParseFrame(c.buf, off)
		if !ok {
			if reason == "bad_length" {
				streamErr = "Kiro 事件流帧长度异常，已终止解析"
				c.buf = c.buf[:0]
				return out, streamErr
			}
			// 半帧：等下一块
			c.buf = c.buf[off:]
			return out, ""
		}
		off = frame.Next
		out += KiroStreamEvent(c.state, KiroFrameEvent(frame))
		if c.state.Err != "" {
			streamErr = c.state.Err
			return out, streamErr
		}
	}
}

// Err 返回转换过程中的错误（若已终止）
func (c *KiroStreamConverter) Err() string { return c.state.Err }

// ---------------------------------------------------------------- 非流式

// KiroCompletionFromEvents 非流式：整段事件流 → chat.completion JSON
func KiroCompletionFromEvents(raw []byte, model string) ([]byte, error) {
	acc := map[string]any{
		"content": "",
		"last":    "",
		"tools":   []KiroToolSlot{},
		"order":   map[string]int{},
		"error":   "",
	}
	off := 0
	for {
		ok, frame, _ := KiroParseFrame(raw, off)
		if !ok || !frame.ok() {
			break
		}
		off = frame.Next
		ev := KiroFrameEvent(frame)
		switch ev.Type {
		case KiroEventText:
			if ev.Content != acc["last"] {
				acc["last"] = ev.Content
				acc["content"] = acc["content"].(string) + ev.Content
			}
		case KiroEventTool:
			doc := ev.Data
			idx := KiroToolSlotIndex(doc, acc["tools"].([]KiroToolSlot), acc["order"].(map[string]int))
			acc["tools"].([]KiroToolSlot)[idx].Arguments += kiroToolInput(doc)
		case KiroEventError:
			acc["error"] = ev.Message
		}
	}

	if acc["error"] != "" {
		b, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": acc["error"],
				"type":    "upstream_error",
			},
		})
		return b, nil
	}

	content := acc["content"].(string)
	tools := acc["tools"].([]KiroToolSlot)
	if content == "" && len(tools) == 0 {
		b, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": "Kiro 上游返回空响应或无法解析的 Event Stream",
				"type":    "upstream_error",
			},
		})
		return b, nil
	}

	message := map[string]any{"role": "assistant", "content": content}
	if len(tools) > 0 {
		toolCalls := []any{}
		for _, t := range tools {
			args := t.Arguments
			if args == "" {
				args = "{}"
			}
			toolCalls = append(toolCalls, map[string]any{
				"id":       t.ID,
				"type":     "function",
				"function": map[string]any{"name": t.Name, "arguments": args},
			})
		}
		message["tool_calls"] = toolCalls
	}

	finish := "stop"
	if len(tools) > 0 {
		finish = "tool_calls"
	}
	b, _ := json.Marshal(map[string]any{
		"id":      "chatcmpl-" + randomHex(16),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": finish,
		}},
	})
	return b, nil
}

// 给 frame 加个便捷方法
func (f *KiroFrame) ok() bool { return true }

var _ = fmt.Sprintf
