// 管理端密钥列表（只读查询，含密钥掩码回显）。
//
// 从 adminkeys.go 拆出（该文件原 adminKeys 函数 211 行，超函数 50 行目标线）。
// 拆分依据：列表是「读 + 字段脱敏」，与 actions 的「写库 + 清缓存」影响面不同——
// 读路径出错只是展示错，写路径出错会改错密钥权限。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// adminKeysList 密钥列表（不含明文，key 字段只回掩码）
func (s *Server) adminKeysList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT k.id, k.user_id, k.name, k.key_type, k.key_tiers, k.tier_locked, k.billing_mode, k.auto_order, k.enabled, k.ds_opt,
	        k.rep_detect, k.daily_limit, k.quota_limit, k.quota_used,
	        k.request_count, k.prefer, k.compat_json, k.created_at, u.username owner_name,
	        COALESCE(u.is_contributor, 0) owner_contributor,
	        k.rpm_limit, k.trim_accept, k.dsh_session_accept, k.auto_gen_session_id,
	        k.ip_whitelist, k.ip_blacklist, k.allowed_models, k.allowed_sources, k.max_concurrent, k.tpm_limit
	 FROM client_keys k LEFT JOIN users u ON u.id = k.user_id
	 ORDER BY k.id DESC`)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":         appInt(row, "id"),
			"user_id":    app.IntPtrOf(row, "user_id"),
			"owner_name": strOf(row, "owner_name"),
			// 所属用户是否贡献者：前端据此把「专享」渲染成只读已勾。
			// 不下发的话管理端看不到该用户的专享档位。
			"owner_contributor": appInt(row, "owner_contributor"),
			"name":              strOf(row, "name"),
			"key_type":          app.IntPtrOf(row, "key_type"),
			"key_tiers":         appInt(row, "key_tiers"),
			// 档位锁定：1=严格按 key_tiers（自我限制），0=跟随用户等级+额度
			"tier_locked": appInt(row, "tier_locked"),
			// 计费方式与自动模式顺序：后台设置弹窗回显，与用户端口径一致
			"billing_mode": appInt(row, "billing_mode"),
			"auto_order":   strOf(row, "auto_order"),
			"enabled":      appInt(row, "enabled"),
			"ds_opt":       appInt(row, "ds_opt"),
			"rep_detect":   appInt(row, "rep_detect"),
			"daily_limit":  appInt(row, "daily_limit"),
			// 每分钟上限：0=按用户等级默认，-1=不限，>0=该密钥专属
			"rpm_limit": appInt(row, "rpm_limit"),
			// 超长处置：-1=跟随全局，0=拒绝裁剪，1=接受裁剪
			"trim_accept": appInt(row, "trim_accept"),
			// dsh 无会话头时是否接受随机分配：-1=跟随全局，0=拒绝，1=接受
			"dsh_session_accept": appInt(row, "dsh_session_accept"),
			// 客户端未传会话 ID 时是否由平台生成：0=否，1=是
			"auto_gen_session_id": appInt(row, "auto_gen_session_id"),
			"quota_limit":         floatOfAny(row["quota_limit"]),
			"quota_used":          floatOfAny(row["quota_used"]),
			"request_count":       appInt(row, "request_count"),
			"prefer":              strOf(row, "prefer"),
			"compat":              compatOfRow(row),
			"created_at":          strOf(row, "created_at"),
		})
		// 阶段 7 T7.4：访问控制 6 列随列表回显（后台表单编辑需要）
		mergeKeyAccessFields(list[len(list)-1], row)
	}
	// 2026-12-09 修复：本函数从 adminkeys.go 拆出时漏掉了这行响应。
	// 表现是 GET /api/admin?route=keys 回 200 空 body（nginx 日志里
	// 状态 200、字节数 0），前端 api.js 拿不到 ok:true 就抛「请求失败（HTTP 200）」，
	// 管理端密钥页整页空、控制台两条报错。拆文件时把「组装 list」和「写响应」
	// 分到了两个函数里，后半截没跟过来。
	apiOK(w, map[string]any{"keys": list})
}
