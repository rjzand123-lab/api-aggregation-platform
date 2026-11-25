// 本文件由 userapi_part5.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
)

// userKeysKeyQuota key_quota 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeyQuota(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	row, err := s.App.DB.QueryRow(
		"SELECT id, quota_limit, quota_used FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	// 传了 quota_limit 就写库，否则只读。
	//
	// 此前这里只读不写：前端 openQuota() 保存后提示「已更新封顶」，
	// 实际什么都没改（静默失败）。改成读写同路由，避免再新增一个路由。
	// 归属校验已在上面用 user_id 条件完成，不会越权改他人密钥。
	if v, ok := body["quota_limit"]; ok {
		limit := floatOfAny(v)
		if limit < 0 {
			apiErr(w, "封顶金额不能为负", 400)
			return
		}
		if _, _, err := s.App.DB.Exec(
			"UPDATE client_keys SET quota_limit = ? WHERE id = ? AND user_id = ?",
			limit, keyID, uid); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		// 必须清缓存：封顶检查读的是缓存里的 quota_limit，
		// 不清会让新值滞后一个 TTL 才生效。
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{
			"quota_limit": limit,
			"quota_used":  floatOfAny(row["quota_used"]),
		})
		return
	}
	apiOK(w, map[string]any{
		"quota_limit": floatOfAny(row["quota_limit"]),
		"quota_used":  floatOfAny(row["quota_used"]),
	})
}
