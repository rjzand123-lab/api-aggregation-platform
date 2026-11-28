// 探测请求体的构造（从 inputbudget_probe.go 拆出，原文件超 200 行）。
package app

import "strings"

// buildProbeInputBody 构造一个指定 token 规模的探测请求
//
// 用重复的填充文本撑规模：内容必须无害且高度可压缩性低（避免上游
// 内部压缩后实际占用远小于预期，导致探出的上限虚高）。
//
// 用中文填充而不是英文：CJK 约 1 token/字，估算最准；英文约 4 字符/token，
// 换算误差更大，容易让探测规模偏离目标。
func buildProbeInputBody(model string, tokens int) map[string]any {
	if tokens < 1 {
		tokens = 1
	}
	// 约 1 token/字的填充；留一半预算给 user 消息，其余给 system
	unit := "这是用于探测上下文容量的填充文本。"
	need := tokens
	var sb strings.Builder
	for sb.Len() < need {
		sb.WriteString(unit)
	}
	return map[string]any{
		"model":      model,
		"messages":   []any{map[string]any{"role": "user", "content": sb.String()}},
		"max_tokens": 1,
		"stream":     false,
	}
}
