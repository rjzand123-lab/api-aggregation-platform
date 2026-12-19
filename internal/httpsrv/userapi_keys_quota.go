// key_quota 同时承担「消费封顶」与「每日请求上限」两个限额的读写，归属校验始终带 user_id。
package httpsrv

import "net/http"

// userKeysKeyQuota key_quota 路由分支：读取或更新消费封顶 / 每日请求上限。
func (s *Server) userKeysKeyQuota(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	row, err := s.App.DB.QueryRow(
		"SELECT id, quota_limit, quota_used, daily_limit FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}

	quotaLimit := floatOfAny(row["quota_limit"])
	// 未提交 daily_limit 时保留库里的原值，避免只改封顶却顺手重钳日限。
	dailyLimit := appInt(row, "daily_limit")
	_, wantQuota := body["quota_limit"]
	_, wantDaily := body["daily_limit"]
	if !wantQuota && !wantDaily {
		apiOK(w, quotaPayload(quotaLimit, floatOfAny(row["quota_used"]), dailyLimit))
		return
	}

	if wantQuota {
		var ok bool
		quotaLimit, ok = parseQuotaLimit(body["quota_limit"])
		if !ok {
			apiErr(w, "封顶金额不能为负", 400)
			return
		}
	}
	if wantDaily {
		// 与创建时同一口径：负数/超上限统一收敛，不让脏值造出无限或超大日限。
		dailyLimit = clampKeyDailyLimit(appInt(body, "daily_limit"))
	}
	if _, _, err := s.App.DB.Exec(
		"UPDATE client_keys SET quota_limit = ?, daily_limit = ? WHERE id = ? AND user_id = ?",
		quotaLimit, dailyLimit, keyID, uid); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// 必须清缓存：封顶与日限检查都读密钥缓存，不清会让新值滞后一个 TTL 才生效。
	s.App.CacheClear("keys")
	apiOK(w, quotaPayload(quotaLimit, floatOfAny(row["quota_used"]), dailyLimit))
}

func quotaPayload(limit, used float64, daily int) map[string]any {
	return map[string]any{
		"quota_limit": limit,
		"quota_used":  used,
		"daily_limit": daily,
	}
}
