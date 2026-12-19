// 上游「每日额度耗尽」的识别与冷却。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"time"
)

// LongRateLimitMinSeconds 「日级限流」的判定阈值（秒）
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 quota_part2.go ----

// 本文件由 quota.go 按职责拆分而来（原文件超 200 行硬上限）。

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
// 详细决策记录已移入知识库与提交说明。
func (a *App) QuotaResetAt(src map[string]any) time.Time {
	return a.QuotaResetAtFrom(src, a.Now())
}

// QuotaResetAtFrom 「以给定时刻为基准」的下一次刷新点
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) QuotaResetAtFrom(src map[string]any, now time.Time) time.Time {
	if a.loc != nil {
		now = now.In(a.loc)
	}
	h := QuotaResetHour(src)
	next := time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// QuotaCooldownSeconds 额度耗尽时该密钥还要冷却多少秒（至少 1 秒）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) QuotaCooldownSeconds(src map[string]any) int {
	if a.QuotaCooldownUsesReset(src) {
		sec := int(a.QuotaResetAt(src).Sub(a.Now()).Seconds())
		if sec < 1 {
			sec = 1
		}
		if sec > 86400 {
			sec = 86400
		}
		return sec
	}
	sec := a.QuotaCooldownSec(src)
	if sec > 86400 {
		sec = 86400
	}
	return sec
}

// QuotaCooldownMark 把某密钥标记为「额度耗尽冷却」（到刷新时刻为止）
//
// 返回本次冷却秒数。同时写 Redis（热路径）与 api_sources 留痕（后台展示）。
func (a *App) QuotaCooldownMark(src map[string]any, keyID int) int {
	// 2026-12-19 审查修复：总开关关闭时不再写冷却（否则关开关仍累积、重开后复活）
	if !a.RouteCooldownEnabled() {
		return 0
	}
	sec := a.QuotaCooldownSeconds(src)
	if keyID > 0 {
		a.Redis.SetEX("qcd:"+Itoa(keyID), sec, "1")
		// 同步记录建立时刻：quotaCooldownForAccount 要靠它判断「缓存积分
		// 是不是冷却之后刷新的」，否则过期缓存会立刻把这条冷却清掉
		// （见 quota_cooldown_stamp.go）。
		a.QuotaCooldownMarkStamp(keyID, sec)
	}
	// 源级留痕：额度耗尽通常意味着**这个源今天都没额度了**（同一账号池），
	// 写库是为了后台「渠道列表」能直接看出状态；不影响转发判定。
	// 详细决策记录已移入知识库与提交说明。
	if sid := intOf(src, "id"); sid > 0 && a.DB != nil {
		// 留痕必须与 Redis 的 TTL 用同一个口径，否则后台显示的到期时间
		// 与转发实际跳过的时长对不上（固定时长口径下不再等于刷新整点）。
		until := a.Now().Add(time.Duration(sec) * time.Second).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, sid)
		a.l1.del("sources_enabled")
	}
	return sec
}

// LongRateLimitMark 把某密钥标记为「日级限流」长冷却
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) LongRateLimitMark(src map[string]any, keyID int, retryAfter int) int {
	if !a.RouteCooldownEnabled() {
		return 0
	}
	toReset := a.QuotaCooldownSeconds(src) // 到刷新时刻的秒数（上限 24h）
	sec := toReset
	if retryAfter > 0 && retryAfter < sec {
		sec = retryAfter
	}
	if sec < 1 {
		sec = 1
	}
	if sec > 86400 {
		sec = 86400
	}
	if keyID > 0 {
		a.Redis.SetEX("qcd:"+Itoa(keyID), sec, "1")
		// 与 QuotaCooldownMark 同一口径：日级限流写 qcd 也要留建立时刻
		a.QuotaCooldownMarkStamp(keyID, sec)
	}
	if sid := intOf(src, "id"); sid > 0 && a.DB != nil {
		until := a.Now().Add(time.Duration(sec) * time.Second).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, sid)
		if a.l1 != nil {
			a.l1.del("sources_enabled")
		}
	}
	return sec
}

// QuotaCooldownActive 该密钥是否处于「额度耗尽」冷却
//
// 受总开关 route_cooldown_enabled 控制（2026-11-29 修复，与 KeyCooldownActive
// 同批）：关掉开关即不再用额度冷却拦请求。QuotaCooldownRemaining 是展示用的
// 剩余时长查询，不加开关判断（见 KeyCooldownActive 的说明）。
func (a *App) QuotaCooldownActive(keyID int) bool {
	if !a.RouteCooldownEnabled() || keyID <= 0 {
		return false
	}
	// 未接 Redis 时无冷却状态（单测 / 安装向导阶段）。
	// 2026-11-30 修复：改造前这里直接解引用 nil Pool 会 panic，
	// 而本函数在请求路径上（prepareKeyCandidates 逐个候选账号调用）。
	if a.Redis == nil {
		return false
	}
	ttl, err := a.Redis.TTL("qcd:" + Itoa(keyID))
	if err != nil {
		return false
	}
	return ttl != -2
}

// QuotaCooldownRemaining 该密钥额度冷却剩余秒数（0 = 不在冷却）
func (a *App) QuotaCooldownRemaining(keyID int) int {
	if keyID <= 0 || a.Redis == nil {
		return 0
	}
	ttl, err := a.Redis.TTL("qcd:" + Itoa(keyID))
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
	a.Redis.Del("qcd:" + Itoa(keyID))
}
