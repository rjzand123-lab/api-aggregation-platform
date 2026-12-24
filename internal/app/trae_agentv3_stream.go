// Trae agent-v3 SSE 事件流 → 旧 Trae 命名事件（output/token_usage/done/error），
// 复用现有 TraeStreamConverter / TraeCompletionFromSSE 链路。
// 只有思考、没有正文/工具调用的终止一律按失败上报，不伪造正文。
package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// traeA3ToolSlot 一个工具调用的分片参数
type traeA3ToolSlot struct {
	id        string
	name      string
	fragments []any
}

// traeA3TranslateState agent-v3 SSE 翻译状态机
type traeA3TranslateState struct {
	allowed      map[string]bool
	sawText      bool
	sawReasoning bool
	sawTerminal  bool
	taskComplete *bool
	finishReason string
	errorSeen    bool
	finalized    bool

	toolCalls map[string]*traeA3ToolSlot
	toolOrder []string
	usage     map[string]any
	out       strings.Builder
}

// newTraeA3TranslateState 构造翻译状态
func newTraeA3TranslateState(allowed map[string]bool) *traeA3TranslateState {
	if allowed == nil {
		allowed = map[string]bool{}
	}
	return &traeA3TranslateState{
		allowed:      allowed,
		finishReason: "stop",
		toolCalls:    map[string]*traeA3ToolSlot{},
		usage:        map[string]any{},
	}
}

// traeA3First 取第一个非 nil 字段值
func traeA3First(record map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := record[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// record 往旧 Trae SSE 缓冲写一帧
func (s *traeA3TranslateState) record(event string, payload any) {
	s.out.WriteString("event: " + event + "\ndata: " + mustJSONLine(payload) + "\n\n")
}

// emitOutput 吐一条旧 output 事件
func (s *traeA3TranslateState) emitOutput(text, reasoning string) {
	delta := map[string]any{}
	if text != "" {
		delta["response"] = text
		s.sawText = true
	}
	if reasoning != "" {
		delta["reasoning_content"] = reasoning
		s.sawReasoning = true
	}
	if len(delta) == 0 {
		return
	}
	s.record("output", delta)
}

// emitError 吐一条旧 error 事件
func (s *traeA3TranslateState) emitError(err any) {
	payload, ok := err.(map[string]any)
	if !ok || payload == nil {
		payload = map[string]any{"message": fmt.Sprint(err)}
	}
	s.record("error", payload)
	s.errorSeen = true
}

// flushUsage 吐已累计的用量
func (s *traeA3TranslateState) flushUsage() {
	if len(s.usage) == 0 {
		return
	}
	s.record("token_usage", s.usage)
}

// errResult 终止时的错误文案：区分“仅思考”与“完全无内容”
func (s *traeA3TranslateState) errResult() string {
	incomplete := s.taskComplete != nil && !*s.taskComplete
	switch {
	case s.sawReasoning && incomplete:
		return "agent-v3 finished without delivering an answer: only thinking content was produced (task_completion=false; the turn may have been truncated or the thinking budget exhausted). Lower the thinking effort or switch models and retry."
	case s.sawReasoning:
		return "agent-v3 produced only thinking content, with no answer text or tool call"
	case incomplete:
		return "agent-v3 finished with task_completion=false and produced no answer text or tool call"
	default:
		return "agent-v3 produced no answer text or tool call"
	}
}

// finalize 结束收尾：工具调用优先，其次正文，否则报无内容
func (s *traeA3TranslateState) finalize() {
	if s.finalized || s.errorSeen {
		return
	}
	s.finalized = true
	if calls := s.buildToolCalls(); len(calls) > 0 {
		s.record("output", map[string]any{"tool_calls": calls})
		s.flushUsage()
		s.record("done", map[string]any{"finish_reason": "tool_calls"})
		return
	}
	if s.sawText {
		s.flushUsage()
		fr := "stop"
		if s.finishReason == "length" {
			fr = "length"
		} else if s.taskComplete != nil && !*s.taskComplete {
			// 上游明确 task_completion=false 且正文已截断/不完整：按 length 告诉客户端，
			// 避免以 stop 收尾让客户端误以为回答完整（复读熔断等截断也遵循同一语义）。
			fr = "length"
		}
		s.record("done", map[string]any{"finish_reason": fr})
		return
	}
	// 只回了思考链、没有正文与工具调用：上游本轮没有交付可用的回答。
	// 1214 等模型思考预算耗尽或上游截断时会这样收尾（task_completion=false）。
	s.flushUsage()
	s.emitError(map[string]any{"message": s.errResult()})
}

// buildToolCalls 合并分片参数、解包 run_mcp 与 client_ 前缀
func (s *traeA3TranslateState) buildToolCalls() []any {
	calls := make([]any, 0, len(s.toolOrder))
	index := 0
	for _, key := range s.toolOrder {
		slot := s.toolCalls[key]
		if slot == nil {
			continue
		}
		rawArgs := traeA3MergeToolArguments(slot.fragments)
		name, args := traeA3UnwrapToolCall(slot.name, rawArgs, s.allowed)
		if strings.TrimSpace(name) == "" {
			continue
		}
		id := slot.id
		if id == "" {
			id = "call_" + randomHex(24)
		}
		calls = append(calls, map[string]any{
			"index": index, "id": id, "type": "function",
			"function": map[string]any{"name": name, "arguments": mustJSONLine(args)},
		})
		index++
	}
	return calls
}

// handleEvent 处理一个 agent-v3 事件
func (s *traeA3TranslateState) handleEvent(name, dataText string) {
	if s.errorSeen || s.sawTerminal {
		return
	}
	var data any
	if json.Unmarshal([]byte(dataText), &data) != nil {
		data = dataText
	}
	record, _ := data.(map[string]any)
	if name == "" {
		if record != nil && (record["code"] != nil || record["error"] != nil) {
			s.emitError(record)
		}
		return
	}
	switch name {
	case "thought":
		if record != nil {
			s.emitOutput(traeA3JoinText(record["thought"]), traeA3JoinText(record["reasoning_content"]))
		}
	case "output", "message":
		if record != nil {
			s.emitOutput(
				traeA3JoinText(traeA3First(record, "response", "content", "message")),
				traeA3JoinText(traeA3First(record, "reasoning_content", "reasoning")),
			)
		}
	case "tool_call":
		if record != nil {
			s.handleToolCall(record)
		}
	case "token_usage":
		traeA3MergeUsage(s.usage, record)
	case "turn_completion", "done", "chat_done":
		s.sawTerminal = true
		if record != nil {
			if record["usage"] != nil || record["total_tokens"] != nil || record["completion_tokens"] != nil {
				traeA3MergeUsage(s.usage, record)
			}
			if name == "turn_completion" {
				if v, ok := record["task_completion"].(bool); ok {
					s.taskComplete = &v
				}
			}
			reason := traeA3First(record, "finish_reason", "stop_reason")
			if rs, ok := reason.(string); ok && rs != "" {
				s.finishReason = traeA3MapFinishReason(rs)
			}
		}
	case "error":
		s.flushUsage()
		if record != nil {
			s.emitError(record)
		} else {
			s.emitError(map[string]any{"message": dataText})
		}
	}
}

// handleToolCall 累计一个 tool_call 事件分片。
// 分片可能首帧带名无 id、后帧带 id 与参数；按 id 优先识别，同 id 冲突保留首个
// 名称；只带参数字段的分片归入最近槽位，避免静默丢失。
func (s *traeA3TranslateState) handleToolCall(record map[string]any) {
	id := strings.TrimSpace(traeA3Str(traeA3First(record, "toolcall_id", "tool_call_id", "toolCallId")))
	toolName := strings.TrimSpace(traeA3Str(traeA3First(record, "tool_name", "toolcall_name", "name")))
	args := traeA3First(record, "arguments", "args")
	hasArgs := args != nil && args != ""

	if id == "" && toolName == "" {
		if hasArgs && len(s.toolOrder) > 0 {
			if last := s.toolCalls[s.toolOrder[len(s.toolOrder)-1]]; last != nil {
				last.fragments = append(last.fragments, args)
			}
		}
		return
	}

	key := id
	if key == "" {
		key = "name:" + toolName
	}
	slot := s.toolCalls[key]
	if slot == nil && id != "" && toolName == "" && len(s.toolOrder) > 0 {
		prevKey := s.toolOrder[len(s.toolOrder)-1]
		if prev := s.toolCalls[prevKey]; prev != nil && prev.id == "" && prev.name != "" {
			delete(s.toolCalls, prevKey)
			s.toolOrder[len(s.toolOrder)-1] = key
			prev.id = id
			slot = prev
			s.toolCalls[key] = slot
		}
	}
	if slot == nil {
		slot = &traeA3ToolSlot{id: id, name: toolName}
		s.toolCalls[key] = slot
		s.toolOrder = append(s.toolOrder, key)
	} else {
		if toolName != "" && slot.name == "" {
			slot.name = toolName
		}
		if id != "" && slot.id == "" {
			slot.id = id
		}
	}
	if hasArgs {
		slot.fragments = append(slot.fragments, args)
	}
}
