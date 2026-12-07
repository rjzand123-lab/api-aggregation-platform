// 管理端设置 · 日志保留期（请求日志 / 余额流水自动过期天数）。
//
// 需求（2026-11-25）：日志默认 7 天过期、余额流水默认 15 天过期，
// 两个天数都要能在系统设置里调整。
//
// 为什么单独成文件而不塞进 adminsettings.go：
// 那个文件已承载质量开关/CDN/调试日志三类扩展，再并进第四类会越过
// 200 行硬上限，且「日志保留」与那三类没有共享逻辑。
//
// 关联：internal/app/logretention.go（过期清理实现与上下限常量）
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminSettingsExtLogRetentionSettings log_retention_settings 路由分支
//
// 返回当前生效值 + 允许区间，让前端能直接渲染输入框的 min/max，
// 而不是在前端硬编码一份（两处硬编码必然漂移）。
func (s *Server) adminSettingsExtLogRetentionSettings(w http.ResponseWriter, r *http.Request) {
	apiOK(w, map[string]any{
		"log_retain_days":         s.App.LogRetainDays(),
		"balance_log_retain_days": s.App.BalanceLogRetainDays(),
		"default_log_days":        app.DefaultLogRetainDays,
		"default_balance_days":    app.DefaultBalanceLogRetainDays,
		"min_days":                app.MinRetainDays(),
		"max_days":                app.MaxRetainDays(),
	})
}

// adminSettingsExtLogRetentionSet log_retention_set 路由分支
//
// 越界值**不静默改成边界值**，而是直接拒绝并说明原因：
// 把「填了 0」悄悄改成 1 天，等于管理员以为关掉了清理、实际每天都在删数据。
func (s *Server) adminSettingsExtLogRetentionSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)

	setOne := func(key, label string) (bool, string) {
		v, ok := body[key]
		if !ok {
			return true, ""
		}
		n := intOfAny(map[string]any{"v": v}, "v")
		if n < app.MinRetainDays() || n > app.MaxRetainDays() {
			return false, label + " 必须在 " + app.Itoa(app.MinRetainDays()) +
				"~" + app.Itoa(app.MaxRetainDays()) + " 天之间"
		}
		if err := s.App.SettingPut(key, app.Itoa(n)); err != nil {
			return false, label + " 保存失败"
		}
		return true, ""
	}

	if ok, msg := setOne(app.SettingLogRetainDays, "请求日志保留天数"); !ok {
		apiErr(w, msg, 400)
		return
	}
	if ok, msg := setOne(app.SettingBalanceLogRetainDays, "余额流水保留天数"); !ok {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{
		"log_retain_days":         s.App.LogRetainDays(),
		"balance_log_retain_days": s.App.BalanceLogRetainDays(),
	})
}

// adminSettingsExtLogPurgeNow log_purge_now 路由分支
//
// 改完保留期后立刻生效，不必等当天调度（调度用日期标记，一天只跑一次）。
func (s *Server) adminSettingsExtLogPurgeNow(w http.ResponseWriter, r *http.Request) {
	reqN := s.App.PurgeExpiredRequestLogs()
	balN := s.App.PurgeExpiredBalanceLogs()
	apiOK(w, map[string]any{"request_logs": reqN, "balance_logs": balN})
}
