// 管理端反代设备指纹路由：读取、重置、清空。
//
// 从 adminrelayaccount.go 拆出（原文件超 200 行、原 adminRelayAccount 函数超 50 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminRelayDeviceGet 读取设备指纹
func (s *Server) adminRelayDeviceGet(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	// 读取某账号当前的设备身份（只读，供「设备身份」二级弹窗回显）
	//
	// 返回「实际生效的值」而不是「覆盖档里存了什么」：
	// 没有覆盖时返回按本机盐派生的默认值，并标记 overridden=false——
	// 否则界面上会显示空白，管理员无法判断到底在用哪组设备号。
	sid := appInt(body, "source_id")
	accountKey := strings.TrimSpace(strOf(body, "account_key"))
	if sid <= 0 || accountKey == "" {
		apiErr(w, "缺少 source_id 或 account_key", 400)
		return
	}
	// 归属校验：用户端只能操作自己的源（见 relay-owner.go）
	if _, ok := s.relaySourceFor(sid, ownerUID); !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	machine, session, overridden, errMsg := s.App.RelayDeviceIdentity(sid, accountKey)
	if errMsg != "" {
		apiErr(w, errMsg, 400)
		return
	}
	apiOK(w, map[string]any{
		"machine_id": machine,
		"session_id": session,
		"overridden": overridden,
	})
}

// adminRelayDeviceReset 重置设备指纹（可选 machine / session）
func (s *Server) adminRelayDeviceReset(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	// 给某账号换一组设备号（X-Machine-ID / X-Session-ID）
	//
	// 为什么需要：上游把设备号当风控维度。账号被标记时换一组干净的设备号
	// 往往就能恢复，而默认设备号由本机盐派生、改盐会影响全站所有账号。
	// 这里按账号覆盖，只影响被点的那一个。
	//
	// which 参数（2026-11-23 新增）：
	//   machine 只随机 Machine-ID（Session-ID 保持原值）
	//   session 只随机 Session-ID（Machine-ID 保持原值）
	//   both / 缺省 两个都换
	//
	// 支持单独随机的原因：有时只需要换会话（上游按会话计数），
	// 而换机器号会被判定为「换了台设备」触发更严的风控。
	sid := appInt(body, "source_id")
	accountKey := strings.TrimSpace(strOf(body, "account_key"))
	if sid <= 0 || accountKey == "" {
		apiErr(w, "缺少 source_id 或 account_key", 400)
		return
	}
	// 归属校验：用户端只能操作自己的源（见 relay-owner.go）
	if _, ok := s.relaySourceFor(sid, ownerUID); !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	src, qerr := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
	if qerr != nil || src == nil {
		apiErr(w, "源不存在", 400)
		return
	}
	which := strings.ToLower(strings.TrimSpace(strOf(body, "which")))
	if which != "machine" && which != "session" {
		which = "both"
	}
	// 需要保留另一个时，先取当前生效值（含默认派生值），避免只换一半变成「半对」——
	// 上游对「机器号与会话号不成对」是明确拒绝的。
	curMachine, curSession, _, _ := s.App.RelayDeviceIdentity(sid, accountKey)
	newMachine, newSession := app.NewRelayDevicePair()
	machine, session := newMachine, newSession
	switch which {
	case "machine":
		session = curSession
	case "session":
		machine = curMachine
	}
	fields := map[string]any{
		"protocol":       strOf(src, "protocol"),
		"device_machine": machine,
		"device_session": session,
		"device_seed":    "manual-" + machine[:8],
	}
	if err := s.App.RelayStateUpsert(sid, accountKey, fields); err != nil {
		serverErr(w, r, "admin_relay_device", "保存设备号失败，请稍后重试", err)
		return
	}
	// 清缓存，让新设备号立刻生效（不必等 TTL）
	app.RelayDeviceOverrideClear(accountKey)
	// 回给前端的必须是「实际生效值」而不是刚写入的原始值：
	// Trae 的 x-device-id 是 16 位纯数字（见 app.traeDigitsFromHex），
	// 直接回 36 位十六进制会让界面显示 A、上游实际收到 B。
	if showM, showS, _, _ := s.App.RelayDeviceIdentity(sid, accountKey); showM != "" {
		machine, session = showM, showS
	}
	apiOK(w, map[string]any{
		"machine_id": machine,
		"session_id": session,
		"which":      which,
	})
}

// adminRelayDeviceClear 清空设备指纹
func (s *Server) adminRelayDeviceClear(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	// 恢复默认：删掉覆盖档，回到"按本机盐派生"
	sid := appInt(body, "source_id")
	accountKey := strings.TrimSpace(strOf(body, "account_key"))
	if sid <= 0 || accountKey == "" {
		apiErr(w, "缺少 source_id 或 account_key", 400)
		return
	}
	// 归属校验：用户端只能操作自己的源（见 relay-owner.go）
	if _, ok := s.relaySourceFor(sid, ownerUID); !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	fields := map[string]any{
		"device_machine": "",
		"device_session": "",
		"device_seed":    "",
	}
	if err := s.App.RelayStateUpsert(sid, accountKey, fields); err != nil {
		serverErr(w, r, "admin_relay_device", "恢复默认设备号失败，请稍后重试", err)
		return
	}
	app.RelayDeviceOverrideClear(accountKey)
	apiOK(w, map[string]any{"ok": true})
}
