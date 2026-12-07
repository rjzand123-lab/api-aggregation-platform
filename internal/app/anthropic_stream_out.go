// Anthropic Messages 流式输出转换：chat SSE → Anthropic 事件流
//
// 对应 PHP common/anthropic-stream-out.php 的 chat_stream_to_anthropic()。
//
// 事件序列（与 PHP 逐字节同序）：
//
//	message_start → ping → content_block_start/delta/stop（可多块）
//	→ message_delta(stop_reason) → message_stop
//
// 设计要点（都是 PHP 里踩过的坑，不要"优化"掉）：
//   - message_start 是**懒发**的：首个有效增量到达时才声明消息。空响应也要在
//     finish 时补发完整序列，否则严格客户端会报 "stream ended without message_start"。
//   - thinking / text / tool_use 是**互斥的开块状态**：切换类型必须先 content_block_stop
//     再开新块，index 单调递增。同一块内的增量只发 content_block_delta。
//   - tool_calls 按 index 去重开块：同一 index 会分多帧增量（首帧带 id/name，
//     后续只带 arguments 片段），只在首帧开块，其后吐 input_json_delta。
//   - 帧缓冲按 "\n\n" 切分：chunk 边界可能落在帧中间，必须跨 chunk 累积。
package app

import (
	"bytes"
	"encoding/json"
	"strings"
)

// frameSepBytes SSE 帧分隔符（responses 转换器共用，避免各自分配）。
var frameSepBytes = []byte("\n\n")

// anthropicOutState chat→Anthropic 转换器的流状态
type anthropicOutState struct {
	buf       []byte      // 未消费完的原始字节缓冲（[]byte+append，避免 += 反复整串复制）
	started   bool        // message_start 是否已发
	ended     bool        // message_stop 是否已发
	openIndex int         // 当前打开的内容块序号；-1 表示无打开块
	openType  string      // 当前打开块类型：thinking / text / tool_use
	nextIndex int         // 下一个可用块序号
	toolMap   map[int]int // chat 侧 tool_call index → Anthropic 侧 content block index
	finish    string      // 上游 finish_reason
	inTokens  int
	outTokens int
	model     string
	msgID     string
}

// AnthropicStreamConverter chat SSE → Anthropic Messages SSE 的流式转换器
type AnthropicStreamConverter struct {
	st anthropicOutState
}

// NewAnthropicStreamConverter 创建转换器
//
// modelHint 上游模型名：chunk 未带 model 字段时用作兜底（客户端会显示这个值）。
func NewAnthropicStreamConverter(modelHint string) *AnthropicStreamConverter {
	return &AnthropicStreamConverter{
		st: anthropicOutState{
			openIndex: -1,
			toolMap:   map[int]int{},
			model:     modelHint,
			msgID:     "msg_" + randomHex(16),
		},
	}
}

// Feed 喂入一段上游原始字节，返回要写给客户端的事件流文本
//
// 返回空串表示这一段还没凑满一帧（继续等下一个 chunk）。
func (c *AnthropicStreamConverter) Feed(chunk string) string {
	// 用 []byte + append 累积，避免 st.buf += chunk 的整串复制；
	// 消费后把剩余字节 copy 回缓冲头部，不长期持有已消费前缀的底层数组。
	buf := append(c.st.buf, chunk...)
	start := 0
	var out strings.Builder
	for {
		rel := bytes.Index(buf[start:], frameSepBytes)
		if rel < 0 {
			break
		}
		pos := start + rel
		c.frame(string(buf[start:pos]), &out)
		start = pos + 2
	}
	if start > 0 {
		c.st.buf = append(buf[:0], buf[start:]...)
	} else {
		c.st.buf = buf
	}
	return out.String()
}

// Finish 流结束时调用：冲刷残留缓冲，补发收尾事件
//
// 上游直接断流（没有 [DONE]）时也必须给出完整的收尾序列，否则客户端会一直等。
func (c *AnthropicStreamConverter) Finish() string {
	var out strings.Builder
	// 残留缓冲里可能还有一帧没被 "\n\n" 终结，尽力解析
	if rest := strings.TrimSpace(string(c.st.buf)); rest != "" {
		c.frame(rest, &out)
		c.st.buf = nil
	}
	c.finishMessage(&out)
	return out.String()
}

// Usage 已采集的 token 用量（写日志与扣费要用）
func (c *AnthropicStreamConverter) Usage() *Usage {
	if c.st.inTokens == 0 && c.st.outTokens == 0 {
		return nil
	}
	u := Usage{Prompt: c.st.inTokens, Completion: c.st.outTokens}
	u.Total = u.Prompt + u.Completion
	return &u
}

// FinishReason 上游结束原因（写 request_logs.finish_reason）
func (c *AnthropicStreamConverter) FinishReason() string { return c.st.finish }

// ---------------------------------------------------------------- 内部

// emit 输出一条 event+data 双行 SSE 帧
//
// Anthropic 客户端按 event 行分派，event 名必须与 data.type 一致。
func (c *AnthropicStreamConverter) emit(out *strings.Builder, event string, data map[string]any) {
	out.WriteString("event: " + event + "\n")
	out.WriteString("data: " + mustJSONLine(data) + "\n\n")
}

// frame 解析一帧 chat SSE 原始文本（"\n\n" 之间的内容）
func (c *AnthropicStreamConverter) frame(raw string, out *strings.Builder) {
	data := ""
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(line[5:])
			break
		}
	}
	if data == "" {
		return
	}
	if data == "[DONE]" {
		c.finishMessage(out)
		return
	}
	var j map[string]any
	if json.Unmarshal([]byte(data), &j) != nil {
		return
	}
	if c.st.model == "" {
		if m, ok := j["model"].(string); ok {
			c.st.model = m
		}
	}
	if u, ok := j["usage"].(map[string]any); ok {
		if _, has := u["prompt_tokens"]; has {
			c.st.inTokens = firstInt(u, "prompt_tokens")
		}
		if _, has := u["completion_tokens"]; has {
			c.st.outTokens = firstInt(u, "completion_tokens")
		}
	}
	ch := firstChoice(j)
	if ch == nil {
		return
	}
	if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
		c.st.finish = fr
	}
	if d, ok := ch["delta"].(map[string]any); ok {
		c.handleDelta(d, out)
	}
}

// firstChoice 取 choices[0]
func firstChoice(j map[string]any) map[string]any {
	choices, ok := j["choices"].([]any)
	if !ok || len(choices) == 0 {
		return nil
	}
	ch, _ := choices[0].(map[string]any)
	return ch
}
