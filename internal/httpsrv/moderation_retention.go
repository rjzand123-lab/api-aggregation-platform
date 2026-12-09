// 违规留证的保留期设置与手动清理（2026-12-09）。
//
// 需求原话：「它居然不能清理」「落盘的话它不要批量占用」「15 天吧」。
//
// 从 moderation_admin.go 拆出：那边已承载配置/记录/规则/自测四条路由，
// 再加「保留期 + 清理」会越过 240 行死线；且这两条路由与「检测配置」
// 没有共享逻辑——一个是配置检测行为，一个是管理磁盘上的证据。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// moderationRetentionSet 保存留证保留天数（moderation_retention_set 路由）
//
// 越界值直接拒绝并说明原因，不静默夹到边界：把「填了 0」悄悄改成 1 天，
// 等于管理员以为关掉了清理、实际每天都在删证据。
func (s *Server) moderationRetentionSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	days, ok := toIntOK(body["retain_days"])
	if !ok {
		apiErr(w, "缺少 retain_days", 400)
		return
	}
	if days < app.MinModerationRetainDays() || days > app.MaxModerationRetainDays() {
		apiErr(w, "保留天数必须在 "+app.Itoa(app.MinModerationRetainDays())+
			"~"+app.Itoa(app.MaxModerationRetainDays())+" 天之间", 400)
		return
	}
	if err := s.App.SettingPut(app.SettingModerationRetainDays, app.Itoa(days)); err != nil {
		serverErr(w, r, "admin_moderation_retention_set", "保存失败，请稍后重试", err)
		return
	}
	apiOK(w, map[string]any{
		"retain_days": s.App.ModerationRetainDays(),
		"disk":        s.App.ModerationDiskUsage(),
	})
}

// moderationPurge 立刻按当前保留期清理一次（moderation_purge 路由）
//
// 与请求日志的「立即清理」同一套语义：保存是配置意图，清理是破坏性动作，
// 两者分开，避免「改了天数顺手删了一批」。
func (s *Server) moderationPurge(w http.ResponseWriter, r *http.Request) {
	// 允许显式指定天数覆盖当前设置（后台「清到只剩 N 天」的一次性操作），
	// 缺省用当前保留期。上限沿用同一套常量，避免被当成「删全部」的入口。
	if body, err := decodeJSONBody(r); err == nil {
		if v, ok := toIntOK(body["retain_days"]); ok {
			if v < app.MinModerationRetainDays() || v > app.MaxModerationRetainDays() {
				apiErr(w, "保留天数必须在 "+app.Itoa(app.MinModerationRetainDays())+
					"~"+app.Itoa(app.MaxModerationRetainDays())+" 天之间", 400)
				return
			}
			if err := s.App.SettingPut(app.SettingModerationRetainDays, app.Itoa(v)); err != nil {
				serverErr(w, r, "admin_moderation_purge", "保存保留期失败", err)
				return
			}
		}
	}
	removed := s.App.PurgeExpiredModeration()
	apiOK(w, map[string]any{
		"deleted_files": removed,
		"retain_days":   s.App.ModerationRetainDays(),
		"disk":          s.App.ModerationDiskUsage(),
	})
}
