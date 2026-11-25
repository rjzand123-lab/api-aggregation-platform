// 管理端反代账号路由分发：签到、积分刷新、设备指纹管理。
//
// 从 adminrelayaccount.go 拆出（原 adminRelayAccount 单函数 534 行、文件 593 行，均超硬上限）。
// 逻辑本体按职责拆在：
//   - admin-relay-checkin.go：签到（单账号配置 / 一键全签 / 自动签到计划）
//   - admin-relay-credits.go：积分与套餐刷新
//   - admin-relay-device.go：设备指纹读写
package httpsrv

import "net/http"

// adminRelayAccount 反代账号路由分发
func (s *Server) adminRelayAccount(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	switch route {
	case "relay_checkin_save":
		s.adminRelayCheckinSave(w, r, body)
	case "relay_checkin_all":
		s.adminRelayCheckinAll(w, r, body)
	case "relay_checkin_settings":
		s.adminRelayCheckinSettings(w, r, body)
	case "relay_credits_settings":
		s.adminRelayCreditsSettings(w, r, body)
	case "relay_device_get":
		s.adminRelayDeviceGet(w, r, body)
	case "relay_device_reset":
		s.adminRelayDeviceReset(w, r, body)
	case "relay_device_clear":
		s.adminRelayDeviceClear(w, r, body)
	case "relay_credits_refresh":
		s.adminRelayCreditsRefresh(w, r, body)
	}
}
