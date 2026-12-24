// 上游业务码的归一规则（取码见 upstream_code.go）：精确码表 → 子串规则。
package app

import "strings"

// upstreamExactCodes 精确码表（整个业务码等于该值时才命中），来源为各渠道实测。
// 3004/4011 Trae 限流，4026 上下文，4008/14018 额度，10605 排队，434 认证，710* 豆包。
var upstreamExactCodes = map[string]string{
	"4026":      CodeUpstreamContext,
	"4008":      CodeUpstreamQuota,
	"4011":      CodeUpstreamRateLimit,
	"3004":      CodeUpstreamRateLimit,
	"14018":     CodeUpstreamQuota,
	"434":       CodeUpstreamAuth,
	"710022004": CodeUpstreamVerifying,
	"710012001": CodeUpstreamAuth,
	"710020202": CodeUpstreamParam,
	// 10605 上游排队（RESOURCE_LIMIT，见 upstream_queue.go）
	"10605": CodeUpstreamQueue,
	// Qoder 业务码（对齐 dsh-provider-qoder 的 modelBusinessErrors）
	"105":  CodeUpstreamAuth,      // 订阅者认证过期
	"110":  CodeUpstreamQuota,     // 每日用量上限
	"112":  CodeUpstreamQuota,     // 个人 Credits 用尽
	"114":  CodeUpstreamQuota,     // 免费试用账号上限
	"115":  CodeUpstreamQuota,     // 免费订阅额度上限
	"116":  CodeUpstreamQuota,     // Teams 管理员 Credits 用尽
	"117":  CodeUpstreamQuota,     // Teams 成员 Credits 用尽
	"119":  CodeUpstreamQuota,     // Vela 模型免费额度上限
	"122":  CodeUpstreamQuota,     // 计费组 Credits 上限
	"416":  CodeUpstreamParam,     // 无法满足请求范围
	"430":  CodeUpstreamParam,     // 不支持该请求（客户端兼容）
	"100401": CodeUpstreamAuth,    // 自定义模型认证失败
}

// upstreamCodeRules 子串归一的规则表（顺序即优先级）；具体短语必须排在宽泛词之前。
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
