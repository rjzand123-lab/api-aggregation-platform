// 反代账号路由分发：签到、积分刷新、设备指纹管理。
//
// 详细决策记录已移入知识库与提交说明。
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
	case "relay_wb_thinking":
		s.adminRelayWbThinking(w, r, body)
	case "relay_qoder_settings":
		s.adminRelayQoderSettings(w, r, body)
	case "relay_device_get":
		s.adminRelayDeviceGet(w, r, body, ownerUID)
	case "relay_device_reset":
		s.adminRelayDeviceReset(w, r, body, ownerUID)
	case "relay_device_clear":
		s.adminRelayDeviceClear(w, r, body, ownerUID)
	case "relay_credits_refresh":
		s.adminRelayCreditsRefresh(w, r, body, ownerUID)
	case "relay_account_export", "relay_account_import":
		s.adminRelayTransfer(w, r, body, ownerUID, route)
	}
}

// userRelayRoute 用户端反代「探测/登录/积分」路由分发（2026-11-26）
//
// 详细决策记录已移入知识库与提交说明。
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
	case "trae_draw_image":
		s.adminRelayTraeDrawImage(w, r, uid)
	case "wb_fetch_models":
		s.adminRelayWbFetchModels(w, r, uid)
	case "wb_credits":
		s.adminRelayWbCredits(w, r, uid)
	case "wb_checkin":
		s.adminRelayWbCheckin(w, r, uid)
	case "wb_benefits":
		s.adminRelayWbBenefits(w, r, uid)
	case "wb_benefit_claim":
		s.adminRelayWbBenefitClaim(w, r, uid)
	case "wb_draw_image":
		s.adminRelayWbDrawImage(w, r, uid)
	case "wb_video_submit":
		s.adminRelayWbVideoSubmit(w, r, uid)
	case "wb_video_poll":
		s.adminRelayWbVideoPoll(w, r, uid)
	case "wb_web_search":
		s.adminRelayWbWebSearch(w, r, uid)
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
		s.adminTraeExtraForOwner(w, r, route, uid)

	// ---- 登录流程（凭据由前端内联传入，不查库）----
	case "trae_login_start":
		s.adminTraeLoginStartForOwner(w, r, uid)
	case "trae_login_poll":
		s.adminTraeLoginPollForOwner(w, r, uid)
	case "trae_login_complete":
		s.adminTraeLoginCompleteForOwner(w, r, uid)
	case "wb_login_start":
		s.adminRelayWbLoginStartForOwner(w, r, uid)
	case "wb_login_poll":
		s.adminRelayWbLoginPollForOwner(w, r, uid)
	case "wb_probe_effort":
		s.adminRelayWbProbeEffort(w, r, uid)
	case "wb_model_tps":
		s.adminRelayWbModelTps(w, r, uid)
	case "wb_model_probe":
		s.adminRelayWbModelProbe(w, r, uid)

	// ---- Qoder 专属（PAT 换取凭据 / 模型目录 / 额度 / 每日奖励）----
	// PAT 换取不读库内凭据，无越权面；其余三条内部按 ownerUID 校验归属。
	case "qoder_pat_login":
		s.adminRelayProvidersQoderPatLoginForOwner(w, r, uid)
	case "qoder_oauth_begin", "qoder_oauth_poll":
		s.adminRelayQoderOAuthForOwner(w, r, route, uid)
	case "qoder_probe":
		s.adminRelayProvidersQoderProbe(w, r, uid)
	case "qoder_credits":
		s.adminRelayProvidersQoderCredits(w, r, uid)
	case "qoder_checkin":
		s.adminRelayProvidersQoderCheckin(w, r, uid)
	case "qoder_web_search":
		s.adminRelayQoderWebSearch(w, r, uid)
	case "qoder_image_search":
		s.adminRelayQoderImageSearch(w, r, uid)
	case "qoder_draw_image":
		s.adminRelayQoderDrawImage(w, r, uid)
	case "qoder_video_submit":
		s.adminRelayQoderVideoSubmit(w, r, uid)
	case "qoder_video_poll":
		s.adminRelayQoderVideoPoll(w, r, uid)
	// 单账号可用性测试：uid 用于源归属校验（内联凭据仍允许）
	case "trae_test_account":
		s.adminRelayTestAccount(w, r, uid)
	case "source_key_toggle":
		s.sourceKeyToggleForUser(w, r, uid)

	default:
		apiErr(w, "该反代路由不支持用户端调用: "+route, 403)
	}
}
