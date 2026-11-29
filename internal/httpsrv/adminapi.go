// 管理端 API（/api/admin.php?route=...）。
//
// 对齐 PHP api/admin.php + api/admin-routes/*：
//
//	route 查询参数分发；写操作必须带 X-CSRF-Token；
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
//
// 未迁移的路由明确返回 503（绝不静默返回空数据）。
package httpsrv

import (
	"net/http"
)

// adminRoutes 已迁移的管理端路由
var adminRoutes = map[string]bool{
	"csrf": true, "logout": true, "me": true, "dashboard": true,
	"users": true, "user_create": true, "user_set_level": true, "user_set_relay_enabled": true,
	"user_toggle": true, "user_reset_pass": true, "user_sources": true, "user_batch": true,
	"user_grant_get": true, "user_grant_add": true, "user_grant_save": true, "user_grant_reset": true,
	"user_grant_del": true, "user_grant_usage": true,
	"keys": true, "key_create": true, "key_toggle": true, "key_delete": true,
	"key_type_update": true, "key_ds_toggle": true, "key_rep_toggle": true,
	"key_prefer_toggle": true, "key_batch": true, "key_limit_update": true,
	"logs": true, "logs_purge": true, "log_payload": true,
	"balance_adjust": true, "balance_logs": true, "key_quotas": true, "key_quota_set": true,
	"balance_convert": true, "audit_logs": true,
	// 贡献审核与源评级（2026-11-27 补登记）。
	// 漏登记时 /yqapi/contrib.html 请求 contrib_list 会落到「未迁移路由」，
	// 页面拿不到数据又触发重新登录，表现为「点贡献审核被踢回登录页」。
	"contrib_list": true, "contrib_approve": true, "contrib_reject": true,
	"source_rating_list": true, "source_rating_set": true,
	// 批量保存评级（2026-11-27）：评级页「一键保存全部改动」用。
	"source_rating_set_bulk": true,
	// 用户绑定的上游密钥（2026-11-27）：查看/解绑/手工绑定贡献归属。
	"user_bindings": true, "user_binding_del": true, "user_binding_add": true,
	"price_list": true, "price_save": true, "price_delete": true, "billing_switch": true,
	"price_group_save": true, "price_group_assign": true, "price_models": true,
	"redeem_create": true, "redeem_list": true, "redeem_void": true, "redeem_delete": true,
	"sources": true, "source_save": true, "source_delete": true,
	"source_toggle": true, "source_clone": true,
	"source_fetch_models": true, "source_test": true, "source_key_test": true, "balance": true, "source_speed_test": true, "source_probe_thinking": true,
	"source_probe_input_budget": true,
	"source_key_list":           true, "source_key_toggle": true, "source_keys_toggle_all": true,
	"models": true, "model_save": true, "model_toggle": true,
	"register_status": true, "register_set": true,
	"session_settings": true, "session_set": true,
	"marketing_settings": true, "marketing_set": true,
	"naming_settings": true, "naming_set": true,
	"routing_settings": true, "routing_set": true,
	"self_use_set": true,
	"debug_status": true, "debug_set": true, "debug_log": true,
	"proxy_get": true, "proxy_save": true, "mihomo_control": true,
	"proxy_nodes": true, "proxy_node_select": true,
	"relay_sources": true, "relay_status": true,
	"quality_settings": true, "quality_set": true,
	"rpm_settings": true, "rpm_set": true,
	"repetition_settings": true, "repetition_set": true,
	"payload_settings": true, "payload_set": true,
	"cdn_settings": true, "cdn_set": true, "debug_clear_log": true,
	"holiday_settings": true, "holiday_set": true,
	"log_retention_settings": true, "log_retention_set": true, "log_purge_now": true,
	"wb_protocols": true, "wb_fetch_models": true, "wb_credits": true, "wb_checkin": true,
	"wb_login_start": true, "wb_login_poll": true, "wb_probe_effort": true,
	"kiro_device_start": true, "kiro_device_poll": true,
	"qoder_pat_login": true, "qoder_probe": true, "qoder_credits": true, "qoder_checkin": true,
	"qwencode_device_start": true, "qwencode_device_poll": true,
	"geminicli_creds_check": true, "geminicli_probe": true, "iflow_probe": true,
	"doubao_creds_check": true, "doubao_probe": true,
	"trae_probe": true, "trae_credits": true, "trae_checkin": true, "trae_rates": true,
	"trae_test_account": true,
	"trae_login_start":  true, "trae_login_poll": true,
	"relay_checkin_save": true, "relay_checkin_all": true, "relay_credits_refresh": true,
	"relay_device_reset": true, "relay_device_clear": true, "relay_device_get": true,
	"relay_credits_settings": true,
	"relay_checkin_settings": true,
	"relay_probe":            true, "trae_cred_parse": true, "trae_models_import": true,
}

// adminReadOnlyRoutes 只读路由白名单（允许 GET/HEAD）。
//
// 为什么需要它：checkCSRF 对 GET/HEAD 直接放行（只读请求不该要求 token），
// 于是「写路由用 GET 调用」就绕过了 CSRF 这一层。虽然前端写操作全部走 POST，
// 但防护不能依赖前端自律——后端必须自己把方法收口。
//
// 收口方式用**白名单**而非黑名单：新增写路由时如果忘了在这里登记，
// 默认就是「必须 POST」，漏登记只会更严格，不会更宽松。
// 同理，新增只读路由忘了登记只会被拒（GET 收到 405），不会产生安全缺口。
var adminReadOnlyRoutes = map[string]bool{
	// 会话探针（前端用裸 fetch GET 取 token / 判登录态）
	"csrf": true, "me": true,
	// 各类只读列表与设置读取
	"dashboard": true, "users": true, "user_sources": true, "keys": true,
	"logs": true, "log_payload": true, "balance_logs": true, "key_quotas": true,
	// audit_logs：资金账本查询，纯只读（前端 admin-user-billing-audit.js 用 GET）。
	// 漏登记会导致点「资金账本」只得到 405「该接口仅支持 POST」。
	"audit_logs": true,
	// 贡献审核的两个列表接口：纯只读查询，前端 admin-contrib-page.js 用 GET
	"contrib_list": true, "source_rating_list": true,
	// 用户绑定密钥列表：纯只读查询（前端 admin-user-binding.js 用 GET）
	"user_bindings": true,
	"price_list":    true, "price_models": true,
	"redeem_list": true,
	"sources":     true, "balance": true, "models": true,
	"register_status": true, "session_settings": true, "marketing_settings": true,
	"naming_settings": true, "routing_settings": true,
	"debug_status": true, "debug_log": true,
	"proxy_get": true, "proxy_nodes": true,
	"relay_sources": true, "relay_status": true,
	"quality_settings": true, "repetition_settings": true,
	"rpm_settings":     true,
	"payload_settings": true, "cdn_settings": true,
	"log_retention_settings": true, "holiday_settings": true,
	"wb_protocols": true, "wb_credits": true, "wb_probe_effort": true,
	"qoder_probe": true, "qoder_credits": true,
	"geminicli_creds_check": true, "geminicli_probe": true, "iflow_probe": true,
	"doubao_creds_check": true, "doubao_probe": true,
	"trae_probe": true, "trae_credits": true, "trae_rates": true,
	"relay_credits_settings": true, "relay_checkin_settings": true,
	// 上游密钥列表：纯只读查询（管理端打开「密钥管理」时拉取）。
	// 同组的 toggle / toggle_all 是写操作，**不在此登记**（必须 POST）。
	"source_key_list": true,
}

// 说明：trae_test_account（单账号真实对话测试）**故意不登记在只读白名单**，
// 因为它会真实发起一次对话、消耗额度，必须走 POST 写路由。

// requireWriteMethod 写路由必须是 POST（GET 只放行只读白名单）
func requireWriteMethod(w http.ResponseWriter, r *http.Request, route string, readOnly map[string]bool) bool {
	if r.Method == http.MethodPost {
		return true
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && readOnly[route] {
		return true
	}
	apiErr(w, "该接口仅支持 POST", 405)
	return false
}
