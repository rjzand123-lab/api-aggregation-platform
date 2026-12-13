// 上游业务码的归一规则：把上游各式各样的业务码收成一组稳定对外码。
//
// 从 upstream_code.go 拆出（原文件 255 行，超 240 行死线）。
// 拆分依据是职责：upstream_code.go 只负责**取**（从各形状的错误体里
// 抠出业务码原值），本文件只负责**翻译**（原值 → 客户端能分支的稳定码）。
// 两者独立可测，混在一起会让「取码」的解析细节淹没「翻译」的规则表。
package app

import "strings"

// upstreamExactCodes 精确码表（整个业务码等于该值时才命中）
//
// 全部来自上游真实报码，逐条有出处：
//
//	4026        Trae 上下文超限（见 trae_part5.go）
//	4008        Trae 配额用尽（见 response_state.go）
//	4011        Trae 限流（见 trae_part4.go）
//	14018       429 里的额度耗尽码（见 failover_attempt.go 的实测注释）
//	434         iFlow 的 apiKey 无效（用 status 表达，见 iflow_part2.go）
//	710022004   豆包人机验证风控（见 doubao_normalize.go）
//	710012001   豆包会话失效
//	710020202   豆包请求被拒
var upstreamExactCodes = map[string]string{
	"4026":      CodeUpstreamContext,
	"4008":      CodeUpstreamQuota,
	"4011":      CodeUpstreamRateLimit,
	"14018":     CodeUpstreamQuota,
	"434":       CodeUpstreamAuth,
	"710022004": CodeUpstreamVerifying,
	"710012001": CodeUpstreamAuth,
	"710020202": CodeUpstreamParam,
	// 10605 Qoder 排队（RESOURCE_LIMIT，见 upstream_queue.go）
	"10605": CodeUpstreamQueue,
}

// upstreamCodeRules 子串归一的规则表（顺序即优先级）
//
// 为什么用子串而不是精确匹配：上游的码名并不统一，
// 同一个「上下文超限」可能是 context_length_exceeded / context_length /
// maximum context length / too many tokens。但**具体短语必须排在
// 宽泛词之前**，否则宽泛词会掩盖真实原因（这个坑在 failover_part7.go
// 的 UpstreamFailHint 里已经踩过一次）。
var upstreamCodeRules = []struct {
	needles []string
	code    string
}{
	{[]string{
		"context_length_exceeded", "context length", "context_length",
		"maximum context", "too many tokens", "max_tokens",
	}, CodeUpstreamContext},
	{[]string{
		"insufficient_quota", "insufficient quota", "quota_exceeded",
		"quota exceeded", "exceeded your current quota", "out of credits",
		"no credits", "credit balance is too low", "insufficient_balance",
		"额度已用尽", "额度已用完", "额度不足", "余额不足",
	}, CodeUpstreamQuota},
	{[]string{
		"rate_limit_exceeded", "rate_limit", "rate limit",
		"too many requests", "concurrency", "at capacity",
	}, CodeUpstreamRateLimit},
	{[]string{
		"invalid_api_key", "unauthorized", "authentication_error",
		"invalid token", "api key not valid", "api key is invalid",
	}, CodeUpstreamAuth},
	{[]string{
		"model_not_found", "model not found", "no such model",
		"does not exist", "is not available",
	}, CodeUpstreamModel},
	{[]string{
		"verification", "verify your", "未实名", "实名认证",
		"请先验证", "验证 qq", "人机验证", "captcha",
	}, CodeUpstreamVerifying},
	{[]string{
		"invalid_request_error", "invalid_parameter", "invalid params",
		"unsupported_parameter", "invalidargument", "inference request is invalid",
	}, CodeUpstreamParam},
	{[]string{"timeout", "timed out", "deadline exceeded"}, CodeUpstreamTimeout},
}

// NormalizeUpstreamCode 把上游业务码归一到一组稳定的对外码
//
// 返回空串表示「认不出这个码」——此时调用方应回落到 HTTP 状态码派生的
// error.type，而不是硬套一个 upstream_error（那会把限流也说成通用错误）。
func NormalizeUpstreamCode(raw string) string {
	if raw == "" {
		return ""
	}
	trimmed := strings.TrimSpace(raw)
	// ① 精确码表：先查，避免 "4008" 被 "400" 之类的子串规则误伤
	if c, ok := upstreamExactCodes[trimmed]; ok {
		return c
	}
	// ② 子串规则
	low := strings.ToLower(trimmed)
	for _, rule := range upstreamCodeRules {
		for _, n := range rule.needles {
			if strings.Contains(low, n) {
				return rule.code
			}
		}
	}
	return ""
}

// UpstreamCodePair 一次取到「上游原值 + 归一值」
//
// 调用方通常两者都要：原值落日志、归一值返回客户端。分成两次调用
// 会重复解析同一份 body，这里合并成一个入口。
func UpstreamCodePair(body []byte) (raw, normalized string) {
	raw = UpstreamCodeOf(body)
	if raw == "" {
		return "", ""
	}
	return raw, NormalizeUpstreamCode(raw)
}