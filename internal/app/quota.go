// 上游「每日额度耗尽」的识别与冷却。
//
// 与「限流（429）」的区别：
//
//	限流    —— 这一分钟内别再打，60 秒后恢复（KeyCooldownMark 默认 60s）
//	额度耗尽 —— 今天这家的额度已经用完了，等到**次日刷新时刻**才恢复
//	            （魔塔社区这类每日额度，默认 0 点刷新，可按源配置整点）
//
// 为什么要单独一套：如果把额度耗尽也按 60 秒冷却，那么「今天已经用完」的
// 密钥会在 60 秒后又被选中、又被拒绝，整天反复空打上游；反过来如果把限流
// 按额度耗尽处理，一次偶发 429 就会把源锁到第二天，容量白白损失。
//
// 识别口径（双重判定，都可在源上配置）：
//   - 状态码：api_sources.quota_exhausted_codes（默认 402）—— 这是「需要付费/额度用尽」的标准码
//   - 关键词：api_sources.quota_reset_keywords（默认见 defaultQuotaKeywords）——
//     各家文案不统一，靠响应体兜底（"insufficient_quota" / "额度已用完" / "余额不足" 等）
//
// 状态存两处：
//   - Redis `qcd:<keyID>`  —— 转发链路的热路径只读它（TTL = 距刷新时刻的秒数）
//   - api_sources.quota_exhausted_until —— 仅用于后台展示「这个源今天没额度了」
//
// 关联：internal/app/cooldown.go（KeyCooldown*）、failover.go（判定与回写）
package app

import (
	"strings"
)

// LongRateLimitMinSeconds 「日级限流」的判定阈值（秒）
//
// 上游 Retry-After 超过它就不再当「分钟级限速」处理，而是锁到恢复时刻。
//
// 取值 120 秒（2 分钟）的依据：
//   - 分钟级限速的恢复时间典型是 1~60 秒（日日新等「每分钟 N 次」的形态），
//     120 秒足以覆盖并留余量，不会把它们误锁；
//   - 日级限流的 Retry-After 典型是 3600（1 小时）或 86400（24 小时），
//     远超 120 秒，能稳定识别。
//
// 落在 61~120 秒之间的上游要求按分钟级处理（冷却 60 秒后重试），
// 因为这种量级更可能是「短时突发限流」，等太久反而损失容量。
const LongRateLimitMinSeconds = 120

// defaultQuotaCodes 默认视为「额度耗尽」的状态码
//
// 402 Payment Required 是标准语义；故意**不含** 429（那是限流，60 秒就恢复）
// 与 403（各家把权限问题也报 403，误判会把源锁一整天）。
func defaultQuotaCodes() map[int]bool {
	return map[int]bool{402: true}
}

// defaultQuotaKeywords 默认视为「额度耗尽」的响应体关键词（小写匹配）
//
// 全部来自上游真实文案：OpenAI 兼容网关 "insufficient_quota"、国内上游
// 「额度已用完」「余额不足」、魔塔 "daily limit reached" 等。
var defaultQuotaKeywords = []string{
	"insufficient_quota",
	"insufficient quota",
	"quota exceeded",
	"quota_exceeded",
	"exceeded your current quota",
	// 2026-12-10 补：Trae 渠道流内错误帧的原话是
	//   "Your requests have exceeded the quota."
	// 既不含 "quota exceeded"（词序相反），也不含 "exceeded your current quota"，
	// 于是 200 + 流内报错被当成普通失败：账号不冷却，会话又固定在它上面，
	// 同一个会话连续撞同一把已空账号（request_logs 106599/106611/106612）。
	"exceeded the quota",
	"requests have exceeded",
	"daily limit",
	"daily_limit",
	"out of credits",
	"no credits",
	"credit balance is too low",
	"额度已用完", "额度不足", "额度已耗尽", "今日额度",
	// 2026-11-28 补：WorkBuddy/CodeBuddy 上游的原话是「额度已用尽」，
	// 与上面三个「已用完/不足/已耗尽」都不字面相同，于是 429 + 这句
	// 被当成普通限流、只冷却 60 秒 → 60 秒后又打同一个已空的账号。
	"额度已用尽", "额度用尽",
	// 「购买加量包」是 CodeBuddy 额度耗尽时独有的推销话术，几乎不会出现在
	// 限流文案里，作为额度耗尽的强特征补充。
	"加量包",
	"余额不足", "余额已用完", "免费额度",
}

// longRateLimitKeywords 命中即视为「日级/小时级限流」的关键词（小写匹配）
//
// 为什么必须与 defaultQuotaKeywords 分开（2026-11-23 修复封号风险）：
//
//	上游的 429 有两种语义完全不同的情况——
//	  · **分钟级限速**：每分钟 N 次，过了这一分钟就自动恢复（日日新这类）。
//	    这是本项目大量使用的形态，必须保持 60 秒短冷却，否则锁一整天等于
//	    把「每日额度很大、只是每分钟限速」的优质上游容量白白浪费。
//	  · **日级/小时级限流**：24 小时或到次日才恢复（魔塔社区这类）。
//	    若仍按 60 秒冷却，会一天重打 1440 次——从上游风控视角就是
//	    「被限制后仍高频冲击」，实测后果是账号被封 7 天。
//
//	区分依据：响应体里出现「每天/24小时/明天再来」这类语义。
//	真正的分钟级限流文案不会包含这些词。
var longRateLimitKeywords = []string{
	// 英文：明确的时间跨度
	"24 hours", "24 hour", "per day", "per-day", "daily rate", "daily request",
	"requests per day", "try again tomorrow", "resets at", "reset at",
	"exceeded the daily", "exceeded your daily",
	// 英文：明确的日额度语义（部分上游把日限流也写成 quota）
	"daily quota",
	// 中文：日级限流文案
	"每天", "每日", "今日请求", "今日次数", "明天再", "次日",
	"24小时", "二十四小时", "一天后", "今日上限",
}

// isLongRateLimit 判断一次 429/限流失败是否属于「日级/小时级」限流
//
// 判据（任一命中即算日级）：
//  1. Retry-After 明确指出等待时间超过分钟级阈值（retryAfter > LongRateLimitMinSeconds）
//  2. 响应体命中 longRateLimitKeywords
//
// 为什么优先看 Retry-After：这是上游最权威的表态。很多上游返回
// `429 + Retry-After: 86400`，不依赖任何文案就能判定要等一天。
//
// 参数 retryAfter 为上游 Retry-After 解析出的秒数（0 = 未提供）。
func isLongRateLimit(retryAfter int, body []byte) bool {
	// ① 上游明确要求等待超过阈值
	if retryAfter > LongRateLimitMinSeconds {
		return true
	}
	// ② 响应体语义命中日级关键词
	return quotaBodyMatch(longRateLimitKeywords, body)
}

// QuotaCodes 该源的「额度耗尽」状态码集合
//
// 源上没配时用默认（402）。配置串形如 "402,403"，非法项忽略。
func QuotaCodes(src map[string]any) map[int]bool {
	raw := strings.TrimSpace(strOf(src, "quota_exhausted_codes"))
	if raw == "" {
		return defaultQuotaCodes()
	}
	out := map[int]bool{}
	for _, part := range strings.Split(raw, ",") {
		if n, ok := toIntStrict(strings.TrimSpace(part)); ok && n > 0 {
			out[n] = true
		}
	}
	if len(out) == 0 {
		return defaultQuotaCodes()
	}
	return out
}

// QuotaKeywords 该源的「额度耗尽」关键词（小写）
//
// 源上没配时用 defaultQuotaKeywords；配了则**以配置为准**（管理员可以只留
// 自己那家的文案，避免别家关键词误伤——比如某上游把 "daily limit" 当普通提示）。
func QuotaKeywords(src map[string]any) []string {
	raw := strings.TrimSpace(strOf(src, "quota_reset_keywords"))
	if raw == "" {
		return defaultQuotaKeywords
	}
	out := make([]string, 0, 8)
	for _, part := range strings.Split(raw, ",") {
		s := strings.ToLower(strings.TrimSpace(part))
		if s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return defaultQuotaKeywords
	}
	return out
}

// QuotaExhausted 判定一次失败是否属于「上游额度耗尽」
//
// 判据：状态码命中 **且**（关键词命中 **或** 状态码是 402）
//
// 为什么 402 不要求关键词：402 本身就是「付费/额度」语义，上游常只回一句
// "Payment Required" 不带细节；而其它码（如管理员额外配了 403）必须有
// 关键词兜底，否则会把「账号待验证」这类 403 也判成额度耗尽、锁到第二天。
func QuotaExhausted(src map[string]any, httpCode int, body []byte) bool {
	if httpCode <= 0 || !QuotaCodes(src)[httpCode] {
		return false
	}
	if httpCode == 402 {
		return true
	}
	return quotaBodyMatch(QuotaKeywords(src), body)
}

// quotaBodyMatch 响应体是否命中任一关键词（只查前 4KB）
func quotaBodyMatch(keywords []string, body []byte) bool {
	if len(body) == 0 || len(keywords) == 0 {
		return false
	}
	s := strings.ToLower(string(truncateBytes(body, 4096)))
	for _, kw := range keywords {
		if kw != "" && strings.Contains(s, kw) {
			return true
		}
	}
	return false
}
