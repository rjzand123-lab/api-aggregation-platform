// 上游限流（流内错误帧 / 业务错误信封）的文本识别与账号冷却。
// Trae 把限流放在 HTTP 200 + event:error 里，只有一句英文文案；
// 认不出就会落到 502，且账号不冷却、会话继续撞同一把已限流账号。
package app

import (
	"log"
	"strings"
)

// UpstreamRateLimitCooldownSeconds 上游限流后账号的冷却秒数（18 分钟，与官方 Trae 插件未知限流兜底一致）
const UpstreamRateLimitCooldownSeconds = 1080

// upstreamRateLimitKeywords 明确表达限流的短语（小写）；不含宽泛的 "requests have exceeded"，避免误伤额度文案
var upstreamRateLimitKeywords = []string{
	"exceeded the rate limit",
	"rate limit exceeded",
	"rate_limit_exceeded",
	"too many requests",
}

// UpstreamRateLimitSignal 多段文本任意一段命中限流短语即算（只查前 4KB）
func UpstreamRateLimitSignal(texts ...[]byte) bool {
	for _, raw := range texts {
		if len(raw) == 0 {
			continue
		}
		if len(raw) > 4096 {
			raw = raw[:4096]
		}
		low := strings.ToLower(unescapeJSONText(string(raw)))
		for _, kw := range upstreamRateLimitKeywords {
			if strings.Contains(low, kw) {
				return true
			}
		}
	}
	return false
}

// RateLimitCooldownFromFailure 已确定失败后按文本给该账号记限流冷却，返回冷却秒数（0=不是限流）
func (a *App) RateLimitCooldownFromFailure(src, sk map[string]any, text string) int {
	if a == nil || sk == nil || text == "" {
		return 0
	}
	if !UpstreamRateLimitSignal([]byte(text)) {
		return 0
	}
	keyID := intOf(sk, "id")
	if keyID <= 0 {
		return 0
	}
	if rem := a.KeyCooldownRemaining(keyID); rem >= UpstreamRateLimitCooldownSeconds {
		return rem
	}
	sec := UpstreamRateLimitCooldownSeconds
	got := a.KeyCooldownMark(keyID, &sec)
	if got > 0 {
		log.Printf("上游限流(失败文本)：key=%d src=%d 冷却 %ds", keyID, intOf(src, "id"), got)
	}
	return got
}
