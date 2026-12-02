// 「空回答」识别：推理（reasoning_tokens）吃光了输出预算，正文却为空。
//
// ## 问题现象（2026-11-30 审计实测）
//
// 开了思考的模型在 max_tokens 较小时，上游可能把全部输出预算花在
// 「思考」上，正文一个字都没生成就到上限：
//
//	content = null（或空串）
//	finish_reason = "length"
//	usage.completion_tokens_details.reasoning_tokens > 0
//
// 客户端拿到的是一个「HTTP 200、正常 finish_reason=length」的响应，
// 看起来像正常截断，实际是**空回答**——用户只能看到空白，却不知道为什么，
// 平台还照常按 completion_tokens 扣费。这是「模型越来越笨」的直接来源之一。
//
// ## 修复策略
//
// 检测到该形态时，把响应改判为失败：返回明确错误（告诉用户怎么改），
// 不扣费、记失败日志。
//
// 为什么不自动重试：
//   · 非流式场景下重试意味着再发一次完整请求、用户多等一轮，且同样的
//     max_tokens 下大概率复现（思考预算本就不够）。
//   · 流式场景内容已边收边发给客户端，无法撤回重做。
// 给用户可操作的提示（调大 max_tokens / 关闭思考）比静默重试更诚实。
package app

import "encoding/json"

// EmptyReplyInfo 「空回答」检测结果
type EmptyReplyInfo struct {
	Matched          bool   // 是否命中「思考吃光预算导致空回答」
	ReasoningTokens  int    // 推理消耗的 token（completion_tokens_details.reasoning_tokens）
	CompletionTokens int    // 总完成 token
	FinishReason     string // 上游报的 finish_reason
}

// DetectEmptyReplyFromReasoning 检测响应体是否为「思考吃光预算导致的空回答」
//
// 命中条件（全部满足）：
//  1. choices[0].message.content 为空（null / 空串 / 空数组）
//  2. choices[0].finish_reason == "length"
//  3. usage.completion_tokens_details.reasoning_tokens > 0
//
// 解析失败或不命中时返回 Matched=false，调用方按原响应正常输出。
//
// 注意：只判 content 为空，不排除 tool_calls——工具调用响应正文为空是正常的
// （模型要的是调工具不是说话）。命中 reasoning>0 + length 的同时若有 tool_calls，
// 说明思考挤占了预算但工具调用可能未完成，同样该报。
func DetectEmptyReplyFromReasoning(body []byte) EmptyReplyInfo {
	if len(body) == 0 {
		return EmptyReplyInfo{}
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return EmptyReplyInfo{}
	}
	choices, ok := doc["choices"].([]any)
	if !ok || len(choices) == 0 {
		return EmptyReplyInfo{}
	}
	choice, ok := choices[0].(map[string]any)
	if !ok {
		return EmptyReplyInfo{}
	}
	if strOf(choice, "finish_reason") != "length" {
		return EmptyReplyInfo{}
	}
	if !choiceContentEmpty(choice) {
		return EmptyReplyInfo{}
	}
	rt := reasoningTokensOf(doc)
	if rt <= 0 {
		return EmptyReplyInfo{}
	}
	u := ExtractUsageTokens(doc["usage"])
	return EmptyReplyInfo{
		Matched:          true,
		ReasoningTokens:  rt,
		CompletionTokens: u.Completion,
		FinishReason:     "length",
	}
}

// choiceContentEmpty 判定 choice 的正文是否为空
//
// content 可能是 string、null、或内容块数组（responses 协议）。
// 任意一种形态下「没有文本」都算空。
func choiceContentEmpty(choice map[string]any) bool {
	msg, _ := choice["message"].(map[string]any)
	if msg == nil {
		// 流式聚合后的某些形态可能把 content 直接放 choice 下
		msg = choice
	}
	content, ok := msg["content"]
	if !ok || content == nil {
		return true
	}
	switch v := content.(type) {
	case string:
		return v == ""
	case []any:
		for _, b := range v {
			bm, _ := b.(map[string]any)
			if bm != nil && strOf(bm, "type") == "text" {
				if strOf(bm, "text") != "" {
					return false
				}
			}
		}
		return true
	}
	return false
}

// reasoningTokensOf 从 usage 里取推理 token 数
//
// 兼容几种上游写法：
//   - usage.completion_tokens_details.reasoning_tokens（OpenAI / DeepSeek 标准）
//   - usage.reasoning_tokens（部分中转直接平铺）
func reasoningTokensOf(doc map[string]any) int {
	usage, _ := doc["usage"].(map[string]any)
	if usage == nil {
		return 0
	}
	if d, ok := usage["completion_tokens_details"].(map[string]any); ok {
		if n := firstInt(d, "reasoning_tokens"); n > 0 {
			return n
		}
	}
	return firstInt(usage, "reasoning_tokens")
}
