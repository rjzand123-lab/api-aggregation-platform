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
	"time"
)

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
	"daily limit",
	"daily_limit",
	"out of credits",
	"no credits",
	"credit balance is too low",
	"额度已用完", "额度不足", "额度已耗尽", "今日额度",
	"余额不足", "余额已用完", "免费额度",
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

// QuotaResetHour 该源每日额度的刷新整点（0-23，默认 0 = 零点）
func QuotaResetHour(src map[string]any) int {
	h := intOf(src, "quota_reset_hour")
	if h < 0 || h > 23 {
		return 0
	}
	return h
}

// QuotaResetAt 下一次额度刷新的时间点（站内时区）
//
// 语义：以「今天/明天的 resetHour:00:00」为刷新点。
//   - 当前时间早于今天该整点 → 今天该整点
//   - 否则 → 明天该整点
//
// resetHour=0 时即「次日零点」，与需求默认值一致。
func (a *App) QuotaResetAt(src map[string]any) time.Time {
	now := a.Now()
	h := QuotaResetHour(src)
	next := time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// QuotaCooldownSeconds 额度耗尽时该密钥还要冷却多少秒（至少 1 秒）
//
// 上限 86400（24 小时）：resetHour 配置异常时也不会写出超长键。
func (a *App) QuotaCooldownSeconds(src map[string]any) int {
	sec := int(a.QuotaResetAt(src).Sub(a.Now()).Seconds())
	if sec < 1 {
		sec = 1
	}
	if sec > 86400 {
		sec = 86400
	}
	return sec
}

// QuotaCooldownMark 把某密钥标记为「额度耗尽冷却」（到刷新时刻为止）
//
// 返回本次冷却秒数。同时写 Redis（热路径）与 api_sources 留痕（后台展示）。
func (a *App) QuotaCooldownMark(src map[string]any, keyID int) int {
	sec := a.QuotaCooldownSeconds(src)
	if keyID > 0 {
		a.Redis.SetEX("qcd:"+itoa(keyID), sec, "1")
	}
	// 源级留痕：额度耗尽通常意味着**这个源今天都没额度了**（同一账号池），
	// 写库是为了后台「渠道列表」能直接看出状态；不影响转发判定。
	if sid := intOf(src, "id"); sid > 0 {
		until := a.QuotaResetAt(src).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, sid)
		a.l1.del("sources_enabled")
	}
	return sec
}

// QuotaCooldownActive 该密钥是否处于「额度耗尽」冷却
func (a *App) QuotaCooldownActive(keyID int) bool {
	if keyID <= 0 {
		return false
	}
	ttl, err := a.Redis.TTL("qcd:" + itoa(keyID))
	if err != nil {
		return false
	}
	return ttl != -2
}

// QuotaCooldownRemaining 该密钥额度冷却剩余秒数（0 = 不在冷却）
func (a *App) QuotaCooldownRemaining(keyID int) int {
	if keyID <= 0 {
		return 0
	}
	ttl, err := a.Redis.TTL("qcd:" + itoa(keyID))
	if err != nil || ttl <= 0 {
		return 0
	}
	return int(ttl)
}

// QuotaCooldownClear 成功一次即清除额度冷却
func (a *App) QuotaCooldownClear(keyID int) {
	if keyID <= 0 {
		return
	}
	a.Redis.Del("qcd:" + itoa(keyID))
}

// QuotaCooldownMinRemaining 一组密钥里最早恢复的额度冷却剩余秒数
func (a *App) QuotaCooldownMinRemaining(keyIDs []int) int {
	min := -1
	for _, id := range keyIDs {
		rem := a.QuotaCooldownRemaining(id)
		if rem <= 0 {
			return 0
		}
		if min < 0 || rem < min {
			min = rem
		}
	}
	if min < 0 {
		return 0
	}
	return min
}
