// Kiro 响应转换：AWS Event Stream 二进制帧 → OpenAI chat 形状。
//
// 对应 PHP common/kiro-stream.php：
//   - 流式：逐帧转换为 chat.completion.chunk 的 SSE
//   - 非流式：整段聚合为 chat.completion JSON
//
// 关键点（来自 PHP 注释）：
//   - 工具调用分多帧下发（name 帧、input 增量帧、stop 帧），需按 toolUseId 建槽位累积
//   - 正文帧可能重复，用 last 去重
//   - messageMetadataEvent 是收尾信号，据此发 finish_reason
package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// KiroToolSlot 一个工具调用槽位
type KiroToolSlot struct {
	ID         string
	Name       string
	Arguments  string
	Named      bool
}

// KiroStreamState 流式转换状态
type KiroStreamState struct {
	ID      string
	Created int64
	Model   string
	Tools   []KiroToolSlot
	Order   map[string]int
	Last    string
	Done    bool
	Err     string
}

// NewKiroStreamState 初始化流式状态
func NewKiroStreamState(model string) *KiroStreamState {
	return &KiroStreamState{
		ID:      "chatcmpl-" + randomHex(16),
		Created: time.Now().Unix(),
		Model:   model,
		Tools:   []KiroToolSlot{},
		Order:   map[string]int{},
		Last:    "",
		Done:    false,
		Err:     "",
	}
}

// kiroToolInput 取 toolUseEvent 的增量参数
func kiroToolInput(doc map[string]any) string {
	// input 可能是 dict（序列化）或字符串
	if v, ok := doc["input"]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return ""
}

// KiroToolSlotIndex 取/建工具槽位（对齐 PHP kiro_tool_slot）
func KiroToolSlotIndex(doc map[string]any, tools []KiroToolSlot, order map[string]int) int {
	id := strings.TrimSpace(strOf(doc, "toolUseId"))
	name := strings.TrimSpace(strOf(doc, "name"))
	// 续帧可能只带 input：无 id 无 name 时归到最后一个槽位
	if id == "" && name == "" && len(tools) > 0 {
		return len(tools) - 1
	}
	key := ""
	if id != "" {
		key = "id:" + id
	} else {
		key = "name:" + name
	}
	if idx, ok := order[key]; ok {
		// 补名字
		if name != "" && tools[idx].Name == "" {
			tools[idx].Name = name
		}
		return idx
	}
	idx := len(tools)
	order[key] = idx
	if id == "" {
		id = "call_" + randomHex(12)
	}
	tools = append(tools, KiroToolSlot{ID: id, Name: name})
	return idx
}

// KiroChatChunk 合成一个 chat.completion.chunk 的 SSE 帧
func KiroChatChunk(st *KiroStreamState, delta map[string]any, finish any) string {
	obj := map[string]any{
		"id":      st.ID,
		"object":  "chat.completion.chunk",
		"created": st.Created,
		"model":   st.Model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finish,
		}},
	}
	b, _ := json.Marshal(obj)
	return "data: " + string(b) + "\n\n"
}

// KiroStreamEvent 处理一个事件并更新状态；返回要发给客户端的 SSE 文本
func KiroStreamEvent(st *KiroStreamState, ev KiroEvent) string {
	switch ev.Type {
	case KiroEventText:
		c := ev.Content
		if c == st.Last {
			return "" // 重复帧去重
		}
		st.Last = c
		return KiroChatChunk(st, map[string]any{"content": c}, nil)

	case KiroEventTool:
		doc := ev.Data
		idx := KiroToolSlotIndex(doc, st.Tools, st.Order)
		tc := map[string]any{
			"index":  idx,
			"type":   "function",
			"function": map[string]any{},
		}
		if !st.Tools[idx].Named && st.Tools[idx].Name != "" {
			st.Tools[idx].Named = true
			tc["id"] = st.Tools[idx].ID
			tc["function"].(map[string]any)["name"] = st.Tools[idx].Name
		}
		in := kiroToolInput(doc)
		if in != "" {
			st.Tools[idx].Arguments += in
			tc["function"].(map[string]any)["arguments"] = in
		}
		if tc["function"].(map[string]any)["name"] == nil &&
			tc["function"].(map[string]any)["arguments"] == nil {
			return ""
		}
		return KiroChatChunk(st, map[string]any{"tool_calls": []any{tc}}, nil)

	case KiroEventMeta:
		if st.Done {
			return ""
		}
		st.Done = true
		finish := "stop"
		if len(st.Tools) > 0 {
			finish = "tool_calls"
		}
		return KiroChatChunk(st, map[string]any{}, finish) + "data: [DONE]\n\n"

	case KiroEventError:
		st.Err = ev.Message
		return ""
	}
	return ""
}

// KiroStreamConverter 流式转换器：AWS Event Stream → chat SSE
type KiroStreamConverter struct {
	state *KiroStreamState
	buf   []byte
}

// NewKiroStreamConverter 构造流式转换器
func NewKiroStreamConverter(modelHint string) *KiroStreamConverter {
	return &KiroStreamConverter{
		state: NewKiroStreamState(modelHint),
	}
}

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
