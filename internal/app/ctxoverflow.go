// 上下文超限的现场判定与请求体字符计量（供裁剪重试使用）。
package app

import "strings"

// CtxOverflowDetected 本次失败是否是「上游说上下文太长」
//
// 三个来源按可靠性排序：归一码（已识别的已知码）→ 上游原码 → 错误文本关键词。
// 归一码最准（4026 / context_length_exceeded 都已映射到同一值），
// 文本关键词兜住未登记的新上游措辞。
func CtxOverflowDetected(at *AttemptResult) bool {
	if at == nil {
		return false
	}
	if at.UpstreamCodeNorm == CodeUpstreamContext {
		return true
	}
	if NormalizeUpstreamCode(at.UpstreamCode) == CodeUpstreamContext {
		return true
	}
	return ctxOverflowText(string(at.Body)) || ctxOverflowText(at.Error)
}

// ctxOverflowText 错误文本是否是上下文超限
//
// 只看「太长/超限」这类语义短语，不看任何参数名，避免把
// 「max_tokens 太小」误判成输入超限而白裁一次历史。
func ctxOverflowText(s string) bool {
	if s == "" {
		return false
	}
	for _, n := range []string{
		"context_length_exceeded", "context length", "context_length",
		"maximum context", "max context", "too many tokens", "too long",
		"上下文超限", "上下文过长", "超出上下文", "提示词过长",
	} {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// ctxBodyChars 请求体里「计入上游上下文」的字符总数
//
// 与裁剪的计量口径一致（messageChars + tools 序列化长度），
// 因为裁剪与「这次发了多少」必须是同一把尺子，否则学到的值不可用。
func ctxBodyChars(body map[string]any) int {
	total := 0
	if msgs, ok := body["messages"].([]any); ok {
		for _, m := range msgs {
			total += messageChars(m)
		}
	}
	if tools, ok := body["tools"]; ok && tools != nil {
		if b, err := encodeJSON(tools); err == nil {
			total += len(b)
		}
	}
	return total
}