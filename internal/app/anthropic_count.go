// Anthropic /v1/messages/count_tokens 的本地估算。
//
// 不转发上游：count_tokens 只是客户端的预检，按字符近似即可，
// 避免为此白打一次计费请求（PHP 侧同此策略）。
package app

import (
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"
)

// AnthropicEstimateTokens 字符近似估 token：CJK 约 1 字/token，其余约 4 字符/token
func AnthropicEstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	total := utf8.RuneCountInString(text)
	cjk := 0
	for _, r := range text {
		if isCJK(r) {
			cjk++
		}
	}
	rest := total - cjk
	if rest < 0 {
		rest = 0
	}
	return int(math.Round(float64(cjk) + float64(rest)/4))
}

// isCJK CJK 区段判定（与 PHP 正则一致：日文假名 / 扩展A / 基本区 / 韩文）
func isCJK(r rune) bool {
	switch {
	case r >= 0x3040 && r <= 0x30ff: // 日文假名
		return true
	case r >= 0x3400 && r <= 0x4dbf: // CJK 扩展 A
		return true
	case r >= 0x4e00 && r <= 0x9fff: // CJK 基本区
		return true
	case r >= 0xac00 && r <= 0xd7af: // 韩文
		return true
	}
	return false
}

// AnthropicSystemText 汇总 system 文本
func AnthropicSystemText(system any) string {
	switch s := system.(type) {
	case string:
		return trimSpace(s)
	case []any:
		var out strings.Builder
		for _, b := range s {
			if m, ok := b.(map[string]any); ok {
				out.WriteString(strOf(m, "text"))
			} else {
				out.WriteString(AnthropicTextOf(b))
			}
		}
		return trimSpace(out.String())
	}
	return ""
}

// AnthropicRequestText 汇总请求体里全部待计费文本（system + 消息文本 + 工具定义）
func AnthropicRequestText(body map[string]any) string {
	parts := []string{AnthropicSystemText(body["system"])}
	if msgs, ok := body["messages"].([]any); ok {
		for _, m := range msgs {
			if mm, ok := m.(map[string]any); ok {
				parts = append(parts, AnthropicTextOf(mm["content"]))
			}
		}
	}
	if tools, ok := body["tools"].([]any); ok {
		if b, err := json.Marshal(tools); err == nil {
			parts = append(parts, string(b))
		}
	}
	filtered := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			filtered = append(filtered, p)
		}
	}
	return strings.Join(filtered, "\n")
}

// AnthropicCountTokensResponse count_tokens 应答体（Anthropic 只要求 input_tokens）
func AnthropicCountTokensResponse(body map[string]any) map[string]any {
	n := AnthropicEstimateTokens(AnthropicRequestText(body))
	if n < 1 {
		n = 1
	}
	return map[string]any{"input_tokens": n}
}
