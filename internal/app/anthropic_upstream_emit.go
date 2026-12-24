// Anthropic 上游流式转换器的 emit 辅助：usage 映射、chat chunk 构造与帧 data 提取。
package app

import "strings"

// usageMap 采集到的 usage（全零时返回 nil，避免伪装成上游报了零用量）
func (c *AnthropicChatStreamConverter) usageMap() map[string]any {
	if c.inTokens == 0 && c.outTokens == 0 {
		return nil
	}
	return anthropicUsageToChat(map[string]any{
		"input_tokens":            c.inTokens,
		"output_tokens":           c.outTokens,
		"cache_read_input_tokens": c.cacheRead,
	})
}

// chunk 构造一条 OpenAI chat.completion.chunk SSE 文本
func (c *AnthropicChatStreamConverter) chunk(delta map[string]any, finish any, usage ...map[string]any) string {
	obj := map[string]any{
		"id":      c.id,
		"object":  "chat.completion.chunk",
		"created": c.created,
		"model":   c.model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	if len(usage) > 0 && usage[0] != nil {
		obj["usage"] = usage[0]
	}
	return "data: " + mustJSONLine(obj) + "\n\n"
}

// anthropicFrameData 取一帧 Anthropic SSE 的 data 内容（多行 data 用换行拼接）
func anthropicFrameData(raw string) string {
	lines := make([]string, 0, 2)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "data:") {
			lines = append(lines, strings.TrimSpace(line[5:]))
		}
	}
	return strings.Join(lines, "\n")
}
