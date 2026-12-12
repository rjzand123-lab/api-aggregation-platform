// 挂起提示的 SSE 帧拼装：只拼字节，不写 w、不 flush。
package app

import (
	"strings"
	"time"
)

// 帧格式逐字对齐现有实现，改前先对照：chat 增量帧见 stream_frames.go 的
// ChatFinalChunkWithReason / repetition_abort.go 的 noteFrame；Anthropic 双行帧见
// anthropic_stream_out.go 的 emit（event 行 + data 行 + 空行）。
// 序列化一律走 mustJSONLine（trae_stream_part2.go）以保留中文原样，
// 换掉会让中文字段变 \uXXXX，用户看到的思考里就是乱码。

// moderationPendingNow 拆出来便于测试固定时间戳
var moderationPendingNow = time.Now

// ModerationPendingSSE 生成一条 SSE 思考内容事件（OpenAI 兼容格式）。
// 只负责拼装一条事件，不写 w、不 flush——由调用方决定何时写。
// 走 delta.reasoning_content：本项目思考链的统一字段名（stream_overdraft_test.go、
// trae_stream_part2.go、thinking_probe.go 都是它），前端照它渲染到「思考过程」；
// 不写 content，否则用户会把提示当成正式回答。
func ModerationPendingSSE(model, text string) []byte {
	created := moderationPendingNow().Unix()
	obj := map[string]any{
		"id":      "chatcmpl-" + randomHex(12),
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         map[string]any{"reasoning_content": text},
				"finish_reason": nil,
			},
		},
	}
	return []byte("data: " + mustJSONLine(obj) + "\n\n")
}

// ModerationPendingAnthropicSSE 生成 Anthropic 协议的 thinking 块事件。
//
// 序列是 content_block_start(thinking) → content_block_delta(thinking_delta)，字段与
// anthropic_stream_out_part2.go 的 blockOpen / handleDelta 一致。这里**只开不关**：块留到
// 判定结束后由调用方补 content_block_stop，收尾的 message_delta/message_stop 仍由转换器发。
func ModerationPendingAnthropicSSE(text string) []byte {
	var b strings.Builder
	anthropicBlockStart := map[string]any{
		"type":  "content_block_start",
		"index": 0,
		"content_block": map[string]any{
			"type":     "thinking",
			"thinking": "",
		},
	}
	b.WriteString("event: content_block_start\n")
	b.WriteString("data: " + mustJSONLine(anthropicBlockStart) + "\n\n")

	anthropicBlockDelta := map[string]any{
		"type":  "content_block_delta",
		"index": 0,
		"delta": map[string]any{"type": "thinking_delta", "thinking": text},
	}
	b.WriteString("event: content_block_delta\n")
	b.WriteString("data: " + mustJSONLine(anthropicBlockDelta) + "\n\n")

	return []byte(b.String())
}
