// 管理端「用户自建渠道」设置：是否纳入平台调度 + 账号主收益比例。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminSettingsUserSourceSettings 读取用户渠道设置
func (s *Server) adminSettingsUserSourceSettings(w http.ResponseWriter, _ *http.Request) {
	apiOK(w, map[string]any{
		"use_user_sources": app.BoolToIntVal(s.App.UseUserSourcesEnabled()),
		"payout_percent":   s.App.UserSourcePayoutPercent(),
	})
}

// adminSettingsUserSourceSet 保存用户渠道设置
func (s *Server) adminSettingsUserSourceSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	use := app.BoolToIntVal(body["use_user_sources"])
	pct := appInt(body, "payout_percent")
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if err := s.App.SettingPut(app.SettingUseUserSources, app.Itoa(use)); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	if err := s.App.SettingPut(app.SettingUserSourcePayoutPercent, app.Itoa(pct)); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"saved": map[string]any{
		"use_user_sources": use,
		"payout_percent":   pct,
	}})
}
