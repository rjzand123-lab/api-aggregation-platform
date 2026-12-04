// 渠道检查的账号级诊断（从 source_health.go 按职责拆出）。
//
// source_health.go 只负责源级聚合；本文件负责单账号的冷却原因与剩余时间，
// 两部分的修改频率不同：源级口径跟着路由策略走，账号级口径跟着 key 冷却走。
package app

// sourceKeyHealth 单个账号的诊断结果
func (a *App) sourceKeyHealth(src, sk map[string]any, lastErr string) map[string]any {
	id := intOf(sk, "id")
	enabled := intOf(sk, "enabled")
	cf := intOf(sk, "consecutive_fail")

	kcd := a.KeyCooldownRemaining(id)
	qcd := a.QuotaCooldownRemaining(id)
	creditSec := 0
	var creditsRemain any
	var nextCheckin any
	checkinEnabled := 0
	hasRefresh := false
	var expiresAtMs int64
	if st, ok := a.relayStateOf(src, sk); ok {
		checkinEnabled = st.CheckinEnabled
		if st.CreditsRemain != nil {
			creditsRemain = *st.CreditsRemain
		}
		if st.NextCheckinAt != nil {
			nextCheckin = *st.NextCheckinAt
		}
		creditSec = a.RelayCreditRecover(src, st, a.Now())
	}
	// WorkBuddy：只返回「是否有 refreshToken / 过期时间」，不返回 token。
	if strOf(src, "protocol") == "workbuddy" {
		if cred := WorkBuddyParseCredential(a.SourceKeyPlain(sk)); cred != nil {
			hasRefresh = cred.RefreshToken != ""
			expiresAtMs = cred.ExpiresAtMs
		}
	}

	remaining := kcd
	if qcd > remaining {
		remaining = qcd
	}
	if creditSec > remaining {
		remaining = creditSec
	}

	state := "available"
	reason := ""
	switch {
	case enabled != 1:
		state = "disabled"
		reason = "已停用"
		remaining = 0
	case cf >= SourceKeyMaxFail:
		state = "degraded"
		reason = "连续失败 " + itoa(cf) + " 次，已降级"
	case kcd > 0:
		state = "cooling"
		reason = "限流/凭据冷却"
	case qcd > 0:
		if creditSec > 0 {
			state = "credit"
			reason = "积分用完，等待签到/刷新"
		} else {
			state = "quota"
			reason = "额度/余额耗尽"
		}
	case creditSec > 0:
		state = "credit"
		reason = "积分用完，等待签到/刷新"
	}

	return map[string]any{
		"id":               id,
		"note":             strOf(sk, "note"),
		"enabled":          enabled,
		"state":            state,
		"reason":           reason,
		"remaining":        remaining,
		"last_used":        strOf(sk, "last_used"),
		"consecutive_fail": cf,
		"credits_remain":   creditsRemain,
		"next_checkin_at":  nextCheckin,
		"checkin_enabled":  checkinEnabled,
		"has_refresh":      hasRefresh,
		"expires_at_ms":    expiresAtMs,
		"last_error":       lastErr,
	}
}

// sourceLastErrors 一次查出该源最近 100 条请求，按账号取最新失败摘要
//
// 为什么不逐账号查：request_logs 的 source_key_id 没有索引，
// 每个账号一条 ORDER BY id DESC 会做多次全表扫描；按 source_id 查一次
// 只走 source_id 索引，管理端点击检查时不会拖慢数据库。
func (a *App) sourceLastErrors(sourceID int) map[int]string {
	out := map[int]string{}
	if a == nil || a.DB == nil || sourceID <= 0 {
		return out
	}
	rows, err := a.DB.Query(
		`SELECT source_key_id, status_code, error_message FROM request_logs
		 WHERE source_id = ? ORDER BY id DESC LIMIT 100`, sourceID)
	if err != nil {
		return out
	}
	for _, row := range rows {
		keyID := intOf(row, "source_key_id")
		if keyID <= 0 {
			continue
		}
		if _, seen := out[keyID]; seen {
			continue
		}
		code := intOf(row, "status_code")
		msg := strOf(row, "error_message")
		if code < 400 && msg == "" {
			continue
		}
		if msg == "" {
			out[keyID] = "HTTP " + itoa(code)
			continue
		}
		out[keyID] = "HTTP " + itoa(code) + " " + truncateRunes(msg, 80)
	}
	return out
}
