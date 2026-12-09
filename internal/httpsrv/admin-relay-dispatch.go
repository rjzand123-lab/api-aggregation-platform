// 反代账号路由分发：签到、积分刷新、设备指纹管理。
//
// 从 adminrelayaccount.go 拆出（原 adminRelayAccount 单函数 534 行、文件 593 行，均超硬上限）。
// 逻辑本体按职责拆在：
//   - admin-relay-checkin.go：签到（单账号配置 / 一键全签 / 自动签到计划）
//   - admin-relay-credits.go：积分与套餐刷新
//   - admin-relay-device.go：设备指纹读写
//
// **双端共用（2026-11-26）**：用户现在可以建自己的反代渠道，因此这套账号操作
// 也开放给用户端。两端走同一个分发函数，差异只有 ownerUID：
//
//	管理端调用：ownerUID = 0  → 允许全局源（user_id IS NULL）
//	用户端调用：ownerUID = 当前用户 ID → 只允许自己的源
//
// 归属判定收口在 relay-owner.go，本文件不重复实现。
package httpsrv

import "net/http"

// adminRelayAccount 反代账号路由分发（管理端入口，ownerUID=0）
func (s *Server) adminRelayAccount(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	s.relayAccountDispatch(w, r, route, 0)
}

// userRelayAccount 反代账号路由分发（用户端入口，只允许操作自己的源）
func (s *Server) userRelayAccount(w http.ResponseWriter, r *http.Request, route string, uid int) {
	s.relayAccountDispatch(w, r, route, uid)
}

// relayAccountDispatch 双端共用的分发本体
//
// ownerUID 语义见文件头。所有需要「按源操作」的分支都必须把 ownerUID 传下去，
// 由各 handler 内部调用 relaySourceFor 做归属校验——**不要在这里统一校验**，
// 因为部分分支（如 *_settings 只改全局配置、不含 source_id）不需要源归属。
func (s *Server) relayAccountDispatch(w http.ResponseWriter, r *http.Request, route string, ownerUID int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	switch route {
	case "relay_checkin_save":
		s.adminRelayCheckinSave(w, r, body, ownerUID)
	case "relay_checkin_all":
		s.adminRelayCheckinAll(w, r, body, ownerUID)
	case "relay_checkin_settings":
		s.adminRelayCheckinSettings(w, r, body)
	case "relay_credits_settings":
		s.adminRelayCreditsSettings(w, r, body)
	case "relay_device_get":
		s.adminRelayDeviceGet(w, r, body, ownerUID)
	case "relay_device_reset":
		s.adminRelayDeviceReset(w, r, body, ownerUID)
	case "relay_device_clear":
		s.adminRelayDeviceClear(w, r, body, ownerUID)
	case "relay_credits_refresh":
		s.adminRelayCreditsRefresh(w, r, body, ownerUID)
	}
}

// userRelayRoute 用户端反代「探测/登录/积分」路由分发（2026-11-26）
//
// 与管理端的 adminRelay 是同一批 handler，唯一差异是**显式传入 uid**：
// 这些 handler 内部通过 relayCredential(r, uid) 取凭据，而 relayCredential
// 会按 uid 做归属校验 —— 用户传别人的 source_id 会拿到「渠道不存在或无权操作」。
//
// 为什么单独写一个 switch 而不复用 adminRelay：adminRelay 的签名带 *session
// 且语义是「管理端」，混用会让后来人以为用户端也能操作全局源。分开写虽然
// 重复一份路由名，但把「两端权限不同」这件事写死在代码结构里。
//
// 刻意**不开放**的路由（用户端无此需求，开放即扩大攻击面）：
//
//	relay_checkin_settings / relay_credits_settings  改的是全局配置
//	trae_test_account                                单账号真实对话，成本高且属运维
func (s *Server) userRelayRoute(w http.ResponseWriter, r *http.Request, route string, uid int) {
	switch route {
	// ---- 账号级（读凭据，需归属校验）----
	case "trae_probe":
		s.adminRelayTraeProbe(w, r, uid)
	case "trae_credits":
		s.adminRelayTraeCredits(w, r, uid)
	case "trae_checkin":
		s.adminRelayTraeCheckin(w, r, uid)
	case "trae_rates":
		s.adminRelayTraeRates(w, r, uid)
	case "wb_fetch_models":
		s.adminRelayWbFetchModels(w, r, uid)
	case "wb_credits":
		s.adminRelayWbCredits(w, r, uid)
	case "wb_checkin":
		s.adminRelayWbCheckin(w, r, uid)
	// ---- 不读库内凭据（纯协议元数据 / 前端上传内容解析）----
	// 这三个不碰 api_sources/source_keys，无越权面，直接复用入口函数：
	//   relay_probe   只查静态协议表拿 default_url
	//   trae_cred_parse / trae_models_import 只解析前端上传的字节
	case "relay_probe":
		// 传 uid：用户端探测只回结果，不写 relay_probe_* 全局设置
		//（见 adminextra_part2.go 的 relayProbeRun 注释）。
		s.relayProbeRun(w, r, uid)
	case "wb_protocols":
		s.adminRelayWbProtocols(w, r)
	case "trae_cred_parse", "trae_models_import":
		s.adminTraeExtra(w, r, route)

	// ---- 登录流程（凭据由前端内联传入，不查库）----
	case "trae_login_start":
		s.adminTraeLoginStart(w, r)
	case "trae_login_poll":
		s.adminTraeLoginPoll(w, r)
	case "trae_login_complete":
		s.adminTraeLoginComplete(w, r)
	case "wb_login_start":
		s.adminRelayWbLoginStart(w, r)
	case "wb_login_poll":
		s.adminRelayWbLoginPoll(w, r)
	case "wb_probe_effort":
		s.adminRelayWbProbeEffort(w, r)

	default:
		apiErr(w, "该反代路由不支持用户端调用: "+route, 403)
	}
}
