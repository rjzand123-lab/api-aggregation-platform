// Trae agent-v3 SSE 事件 → 旧 Trae 命名事件（output/token_usage/done/error），
// 复用现有 TraeStreamConverter / TraeCompletionFromSSE 链路。
package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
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

// ---- 事件状态机 ----

// newTraeA3TranslateState 构造翻译状态
func newTraeA3TranslateState(allowed map[string]bool) *traeA3TranslateState {
	if allowed == nil {
		allowed = map[string]bool{}
	}
	return &traeA3TranslateState{
		allowed: allowed, finishReason: "stop",
		toolCalls: map[string]*traeA3ToolSlot{}, usage: map[string]any{},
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
	s.out.WriteString("event: output\ndata: " + mustJSONLine(delta) + "\n\n")
}

// emitError 吐一条旧 error 事件
func (s *traeA3TranslateState) emitError(err any) {
	payload, ok := err.(map[string]any)
	if !ok || payload == nil {
		payload = map[string]any{"message": fmt.Sprint(err)}
	}
	s.out.WriteString("event: error\ndata: " + mustJSONLine(payload) + "\n\n")
	s.errorSeen = true
}

// flushUsage 吐已累计的用量
func (s *traeA3TranslateState) flushUsage() {
	if len(s.usage) == 0 {
		return
	}
	s.out.WriteString("event: token_usage\ndata: " + mustJSONLine(s.usage) + "\n\n")
}

// finalize 结束收尾：工具调用优先，其次正文，否则报无内容
func (s *traeA3TranslateState) finalize() {
	if s.finalized || s.errorSeen {
		return
	}
	s.finalized = true
	if calls := s.buildToolCalls(); len(calls) > 0 {
		s.out.WriteString("event: output\ndata: " + mustJSONLine(map[string]any{"tool_calls": calls}) + "\n\n")
		s.flushUsage()
		s.out.WriteString("event: done\ndata: " + mustJSONLine(map[string]any{"finish_reason": "tool_calls"}) + "\n\n")
		return
	}
	if s.sawText {
		s.flushUsage()
		fr := "stop"
		if s.finishReason == "length" {
			fr = "length"
		}
		s.out.WriteString("event: done\ndata: " + mustJSONLine(map[string]any{"finish_reason": fr}) + "\n\n")
		return
	}
	// 只回了思考链、没有正文与工具调用：上游本轮没有交付可用的回答。
	// 1214 等模型思考预算耗尽或上游截断时会这样收尾（task_completion=false）。
	if s.sawReasoning {
		msg := "agent-v3 returned only reasoning content (no text or tool call)"
		if s.taskComplete != nil && !*s.taskComplete {
			msg = "agent-v3 ended with task_completion=false and only reasoning content (no text or tool call); upstream may have truncated the turn or exhausted the thinking budget"
		}
		s.flushUsage()
		s.emitError(map[string]any{"message": msg})
		return
	}
	msg := "agent-v3 returned no content"
	if s.taskComplete != nil && !*s.taskComplete {
		msg = "agent-v3 ended with task_completion=false and no content"
	}
	s.flushUsage()
	s.emitError(map[string]any{"message": msg})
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
			s.emitOutput(traeA3TextValue(record["thought"]), traeA3TextValue(record["reasoning_content"]))
		}
	case "output", "message":
		if record != nil {
			s.emitOutput(
				traeA3TextValue(traeA3First(record, "response", "content", "message")),
				traeA3TextValue(traeA3First(record, "reasoning_content", "reasoning")),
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

// handleToolCall 累计一个 tool_call 事件分片
func (s *traeA3TranslateState) handleToolCall(record map[string]any) {
	id := strings.TrimSpace(traeA3AsString(traeA3First(record, "toolcall_id", "tool_call_id", "toolCallId")))
	toolName := strings.TrimSpace(traeA3AsString(traeA3First(record, "tool_name", "toolcall_name", "name")))
	if id == "" && toolName == "" {
		return
	}
	key := id
	if key == "" {
		key = "name:" + toolName
	}
	slot := s.toolCalls[key]
	if slot == nil {
		if id == "" {
			id = "call_" + randomHex(24)
		}
		slot = &traeA3ToolSlot{id: id, name: toolName}
		s.toolCalls[key] = slot
		s.toolOrder = append(s.toolOrder, key)
	}
	if toolName != "" {
		slot.name = toolName
	}
	args := traeA3First(record, "arguments", "args")
	if args != nil && args != "" {
		slot.fragments = append(slot.fragments, args)
	}
}

// traeA3MapFinishReason 上游结束原因归一
func traeA3MapFinishReason(reason string) string {
	v := strings.ToLower(strings.TrimSpace(traeA3AsString(reason)))
	switch v {
	case "end_turn":
		return "stop"
	case "tool_use":
		return "tool_calls"
	case "max_tokens":
		return "length"
	case "stop", "length", "tool_calls", "content_filter":
		return v
	}
	return "stop"
}

// ---- 工具分片合并与用量 ----

// traeA3MergeToolArguments 合并分片参数（PR mergeToolArguments 口径）
func traeA3MergeToolArguments(fragments []any) map[string]any {
	type slot struct {
		str      string
		raw      any
		isString bool
	}
	acc := map[string]*slot{}
	order := []string{}
	for _, fragment := range fragments {
		var object any = fragment
		if s, ok := fragment.(string); ok {
			if err := json.Unmarshal([]byte(s), &object); err != nil {
				continue
			}
		}
		rec, _ := object.(map[string]any)
		if rec == nil {
			continue
		}
		keys := make([]string, 0, len(rec))
		for k := range rec {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := rec[key]
			cur := acc[key]
			if cur == nil {
				cur = &slot{}
				acc[key] = cur
				order = append(order, key)
			}
			if vs, ok := value.(string); ok {
				if vs == "" {
					continue
				}
				cur.isString = true
				if cur.str != "" && strings.HasPrefix(vs, cur.str) {
					cur.str = vs
				} else {
					cur.str += vs
				}
			} else {
				cur.raw = value
			}
		}
	}
	if len(order) == 0 {
		for i := len(fragments) - 1; i >= 0; i-- {
			frag := fragments[i]
			var object any = frag
			if s, ok := frag.(string); ok {
				if err := json.Unmarshal([]byte(s), &object); err != nil {
					continue
				}
			}
			if rec, _ := object.(map[string]any); rec != nil {
				return rec
			}
		}
		return map[string]any{}
	}
	result := make(map[string]any, len(order))
	for _, key := range order {
		cur := acc[key]
		if cur.isString {
			result[key] = cur.str
		} else {
			result[key] = cur.raw
		}
	}
	return result
}

// traeA3UnwrapToolCall run_mcp 解包 + client_ 前缀还原
func traeA3UnwrapToolCall(toolName string, args map[string]any, allowed map[string]bool) (string, map[string]any) {
	strip := func(name string) string {
		name = strings.TrimSpace(name)
		if !allowed[name] && strings.HasPrefix(name, "client_") && allowed[name[7:]] {
			return name[7:]
		}
		return name
	}
	name := strip(toolName)
	if name == "run_mcp" {
		innerRaw, _ := traeA3First(args, "tool_name", "name").(string)
		if strings.TrimSpace(innerRaw) != "" {
			innerName := strip(innerRaw)
			var innerArgs any = traeA3First(args, "args", "arguments")
			if s, ok := innerArgs.(string); ok {
				var parsed any
				if json.Unmarshal([]byte(s), &parsed) == nil {
					innerArgs = parsed
				} else {
					innerArgs = map[string]any{"arguments": s}
				}
			}
			innerRecord, _ := innerArgs.(map[string]any)
			if innerRecord == nil {
				innerRecord = map[string]any{}
			}
			return innerName, innerRecord
		}
	}
	return name, args
}

// traeA3NumValue 数字或数字字符串
func traeA3NumValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 {
			return n, true
		}
	case int:
		if n >= 0 {
			return float64(n), true
		}
	case int64:
		if n >= 0 {
			return float64(n), true
		}
	case json.Number:
		if f, err := n.Float64(); err == nil && f >= 0 {
			return f, true
		}
	case string:
		if n != "" {
			for i := 0; i < len(n); i++ {
				if n[i] < '0' || n[i] > '9' {
					return 0, false
				}
			}
			if f, err := strconv.ParseFloat(n, 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

// traeA3MergeUsage 合并 token_usage 事件
func traeA3MergeUsage(target map[string]any, data any) {
	record, _ := data.(map[string]any)
	if record == nil {
		return
	}
	source := record
	if nested, ok := record["usage"].(map[string]any); ok && nested != nil {
		source = nested
	}
	for _, key := range []string{
		"prompt_tokens", "completion_tokens", "total_tokens", "reasoning_tokens",
		"cache_creation_input_tokens", "cache_read_input_tokens", "cached_tokens",
		"prompt_cache_hit_tokens", "prompt_cache_miss_tokens",
	} {
		if f, ok := traeA3NumValue(source[key]); ok {
			target[key] = f
		}
	}
	if _, has := target["prompt_tokens"]; !has {
		if f, ok := traeA3NumValue(source["input_tokens"]); ok {
			target["prompt_tokens"] = f
		}
	}
	if _, has := target["completion_tokens"]; !has {
		if f, ok := traeA3NumValue(source["output_tokens"]); ok {
			target["completion_tokens"] = f
		}
	}
	for _, key := range []string{"credits", "credit", "original_credits"} {
		if v, ok := source[key]; ok && v != nil {
			target[key] = v
		}
	}
	if v, ok := source["billable"]; ok && v != nil {
		if b, ok := v.(bool); ok {
			target["billable"] = b
		} else if n, ok := traeA3NumValue(v); ok {
			target["billable"] = n != 0
		}
	}
	for _, key := range []string{"prompt_tokens_details", "completion_tokens_details"} {
		if details, ok := source[key].(map[string]any); ok && details != nil {
			merged, _ := target[key].(map[string]any)
			if merged == nil {
				merged = map[string]any{}
			}
			for k, v := range details {
				merged[k] = v
			}
			target[key] = merged
		}
	}
	if _, has := target["total_tokens"]; !has {
		p, _ := traeA3NumValue(target["prompt_tokens"])
		c, _ := traeA3NumValue(target["completion_tokens"])
		target["total_tokens"] = p + c
	}
}

// ---- SSE 解析与流式包装 ----

// traeA3Parser 增量 SSE 帧解析（按字节缓冲，UTF-8 跨 chunk 安全）
type traeA3Parser struct {
	buf         []byte
	eventName   string
	dataLines   []string
	sawSseField bool
	onEvent     func(name, data string)
}

// push 喂入一段字节
func (p *traeA3Parser) push(b []byte) {
	p.buf = append(p.buf, b...)
	for {
		idx := bytes.IndexByte(p.buf, '\n')
		if idx < 0 {
			return
		}
		line := string(p.buf[:idx])
		p.buf = p.buf[idx+1:]
		line = strings.TrimSuffix(line, "\r")
		p.handleLine(line)
	}
}

// handleLine 处理一行 SSE
func (p *traeA3Parser) handleLine(line string) {
	if line == "" {
		p.dispatch()
		return
	}
	if strings.HasPrefix(line, ":") {
		return
	}
	field, value := line, ""
	if idx := strings.IndexByte(line, ':'); idx >= 0 {
		field, value = line[:idx], line[idx+1:]
		if strings.HasPrefix(value, " ") {
			value = value[1:]
		}
	}
	switch field {
	case "event":
		p.eventName, p.sawSseField = value, true
	case "data":
		p.dataLines = append(p.dataLines, value)
		p.sawSseField = true
	case "id", "retry":
	default:
		if !p.sawSseField && strings.HasPrefix(strings.TrimSpace(line), "{") {
			p.dataLines = append(p.dataLines, strings.TrimSpace(line))
		}
	}
}

// dispatch 派发当前帧
func (p *traeA3Parser) dispatch() {
	if len(p.dataLines) == 0 {
		p.eventName = ""
		return
	}
	data := strings.Join(p.dataLines, "\n")
	name := p.eventName
	p.eventName, p.dataLines = "", nil
	p.onEvent(name, data)
}

// finish 收尾剩余缓冲
func (p *traeA3Parser) finish() {
	if len(p.buf) > 0 {
		line := strings.TrimSuffix(string(p.buf), "\r")
		p.buf = nil
		p.handleLine(line)
	}
	p.dispatch()
}

// traeA3StreamReader 把 agent-v3 响应流实时翻译为旧 Trae SSE
type traeA3StreamReader struct {
	rc      io.ReadCloser
	state   *traeA3TranslateState
	parser  *traeA3Parser
	buf     []byte // 待输出
	srcDone bool
	srcErr  error
	closed  bool
}

// newTraeA3StreamReader 包装流式响应
func newTraeA3StreamReader(rc io.ReadCloser, allowed map[string]bool) *traeA3StreamReader {
	st := newTraeA3TranslateState(allowed)
	r := &traeA3StreamReader{rc: rc, state: st}
	r.parser = &traeA3Parser{onEvent: st.handleEvent}
	return r
}

// finishOnce 收尾解析并 finalize（幂等）
func (r *traeA3StreamReader) finishOnce() {
	if r.state.finalized || r.state.errorSeen {
		return
	}
	r.parser.finish()
	r.state.finalize()
}

// Read 读翻译后的字节
func (r *traeA3StreamReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.closed {
			return 0, io.EOF
		}
		if r.srcDone {
			if r.srcErr != nil {
				err := r.srcErr
				r.srcErr = nil
				return 0, err
			}
			return 0, io.EOF
		}
		tmp := make([]byte, 8192)
		n, err := r.rc.Read(tmp)
		if n > 0 {
			r.parser.push(tmp[:n])
			if r.state.sawTerminal || r.state.errorSeen {
				r.finishOnce()
				r.srcDone = true
				if n2 := r.state.out.Len(); n2 > 0 {
					r.buf = append(r.buf, r.state.out.String()...)
					r.state.out.Reset()
				}
				break
			}
			if r.state.out.Len() > 0 {
				r.buf = append(r.buf, r.state.out.String()...)
				r.state.out.Reset()
			}
		}
		if err != nil {
			r.finishOnce()
			if r.state.out.Len() > 0 {
				r.buf = append(r.buf, r.state.out.String()...)
				r.state.out.Reset()
			}
			r.srcDone = true
			if err == io.EOF {
				if len(r.buf) == 0 {
					return 0, io.EOF
				}
			} else {
				r.srcErr = err
			}
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

// Close 关闭底层响应流
func (r *traeA3StreamReader) Close() error {
	r.closed = true
	return r.rc.Close()
}

// traeA3TranslateAll 非流式：把整段 agent-v3 SSE 翻译成旧 Trae SSE 文本
func traeA3TranslateAll(raw string, allowed map[string]bool) string {
	st := newTraeA3TranslateState(allowed)
	parser := &traeA3Parser{onEvent: st.handleEvent}
	parser.push([]byte(raw))
	parser.finish()
	st.finalize()
	return st.out.String()
}
