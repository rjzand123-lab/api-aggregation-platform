// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

// ChatToAnthropicResponse chat completion → Anthropic messages 响应形状
//
// 严格对齐 PHP common/anthropic-response.php chat_response_to_anthropic()：
//   - id 用 msg_ 前缀（不是上游 chatcmpl id）
//   - 必定输出 stop_sequence: null（Anthropic 客户端依赖该字段存在）
//   - usage 只在 cached>0 时附加 cache_read_input_tokens
//   - stop_reason: tool_calls/function_call→tool_use，length→max_tokens，其余→end_turn
func ChatToAnthropicResponse(chat map[string]any) map[string]any {
	if chat == nil {
		return map[string]any{}
	}
	if t, _ := chat["type"].(string); t == "message" {
		return chat // 已是 Anthropic 形状
	}

	var choice map[string]any
	if choices, ok := chat["choices"].([]any); ok && len(choices) > 0 {
		choice, _ = choices[0].(map[string]any)
	}
	var msg map[string]any
	if choice != nil {
		msg, _ = choice["message"].(map[string]any)
	}

	// stop_reason 映射
	finish := ""
	if choice != nil {
		finish, _ = choice["finish_reason"].(string)
	}
	stopReason := "end_turn"
	switch finish {
	case "tool_calls", "function_call":
		stopReason = "tool_use"
	case "length":
		stopReason = "max_tokens"
	}

	// usage：只在 cached>0 时附加 cache_read_input_tokens
	usage := map[string]any{"input_tokens": 0, "output_tokens": 0}
	if u, ok := chat["usage"].(map[string]any); ok {
		usage["input_tokens"] = firstInt(u, "prompt_tokens")
		usage["output_tokens"] = firstInt(u, "completion_tokens")
		cached := 0
		if d, ok := u["prompt_tokens_details"].(map[string]any); ok {
			cached = firstInt(d, "cached_tokens")
		}
		if cached == 0 {
			cached = firstInt(u, "cached_tokens")
		}
		if cached > 0 {
			usage["cache_read_input_tokens"] = cached
		}
	}

	return map[string]any{
		"id":            "msg_" + randomHex(16),
		"type":          "message",
		"role":          "assistant",
		"model":         strOf(chat, "model"),
		"content":       chatMessageToAnthropicBlocks(msg),
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         usage,
	}
}

// chatMessageToAnthropicBlocks 把 chat message 转成 Anthropic content 块数组
//
// 对齐 PHP common/anthropic-response.php chat_message_to_anthropic_blocks()：
// reasoning_content → thinking 块，content → text 块，tool_calls → tool_use 块
func chatMessageToAnthropicBlocks(msg map[string]any) []any {
	blocks := make([]any, 0, 3)
	if msg == nil {
		return []any{map[string]any{"type": "text", "text": ""}}
	}
	if reasoning := strOf(msg, "reasoning_content"); reasoning != "" {
		blocks = append(blocks, map[string]any{"type": "thinking", "thinking": reasoning})
	}
	if text := strOf(msg, "content"); text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	if tcs, ok := msg["tool_calls"].([]any); ok {
		for i, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tcm["function"].(map[string]any)
			var input any = map[string]any{}
			if args := strOf(fn, "arguments"); args != "" {
				json.Unmarshal([]byte(args), &input)
			}
			// tool_use.id 必须非空：下游客户端拿它作 tool 结果的配对键，
			// 空 id 会让结果永远配不上（会话落盘时报 toolCallId 与 tool source
			// 不匹配）。上游漏给时按序号兜底生成，保证同一响应内唯一。
			id := strOf(tcm, "id")
			if id == "" {
				id = "toolu_" + randomHex(16) + strconv.Itoa(i)
			}
			blocks = append(blocks, map[string]any{
				"type":  "tool_use",
				"id":    id,
				"name":  strOf(fn, "name"),
				"input": input,
			})
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": ""})
	}
	return blocks
}

// ---------------------------------------------------------------- 请求体编码

// EncodeJSONSafe 编码 JSON 并确保绝不为空（PHP 的 json_encode 失败会返回 false → 空串事故）
func EncodeJSONSafe(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil, ErrEmptyJSON
	}
	return b, nil
}

// ErrEmptyJSON 编码结果异常
var ErrEmptyJSON = errEmptyJSON{}

type errEmptyJSON struct{}

func (errEmptyJSON) Error() string { return "app: JSON 编码结果为空或 null，拒绝发送" }

var _ = time.Now

// ---------------------------------------------------------------- Qoder / Gemini 流式管道

// pipeQoderStream Qoder SSE → OpenAI chat SSE（按原始块读取）
//
// 上游把 OpenAI chunk 包在 {"statusCodeValue":200,"body":"..."} 里，
// body 是字符串，所以必须按 \n\n 找帧边界并做两层解包。
func pipeQoderStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, out StreamOutcome) StreamOutcome {
	conv := NewQoderStreamConverter()
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				_, _ = io.WriteString(w, s)
				flusher.Flush()
				out.WroteAny = true
			}
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			// 客户端断开导致的 context.Canceled 不算上游失败（同 response_part2）
			if err != io.EOF && !errors.Is(err, context.Canceled) {
				out.Err = err
			}
			break
		}
	}
	if conv.SSEError() != "" {
		out.ErrMsg = conv.SSEError()
	}
	// 把流里收集到的用量回填给计费/日志。
	//
	// 这一步此前缺失，导致 qoder 渠道「调用成功但 token 全是 0」：
	// 日志与扣费都靠 out.Usage，而 qoder 走的是独立管道，
	// 不像 PipeStreamProto 那样有 out.Usage = ExtractUsageTokens(u)。
	out.Usage = ExtractUsageTokens(conv.Usage())
	return out
}
