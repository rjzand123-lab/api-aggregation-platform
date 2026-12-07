// ⚠ 待删（2026-12-07，审查 06 🔴4 处理方式 A「明确不支持」）：本文件的响应侧
// 转换器目前**全仓零调用方**，因为 proto=kiro 的源已在选源阶段被跳过、
// 入口返回 501（见 response_proto.go 的 ResponseSideUnsupported）。
// 保留仅为将来真实现响应侧转换时复用；统一清理由负责人处理，勿单独删除。
//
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
	"strings"
	"time"
)

// KiroToolSlot 一个工具调用槽位
type KiroToolSlot struct {
	ID        string
	Name      string
	Arguments string
	Named     bool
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
			"index":    idx,
			"type":     "function",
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
