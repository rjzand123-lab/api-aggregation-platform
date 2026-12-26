package settings

import "strings"

// Dedicated handlers retain validation of interdependent fields (billing plans, OAuth, etc.).
// Do not grant generic config_set permission to bypass those checks.
func init() {
	for group, keys := range map[string]string{
		"legacy":     "account_session_guard admin_menu_layout billing_enforce billing_holidays checkin_enabled checkin_max checkin_min coding_ref_threshold debug_runtime debug_session_observe dsh_session_enforce expose_bare_model_ids frp_mode grant_expire_days holiday_half_off key_exclusive key_session_affinity messages_bound_priority naming_mode part_exhaust_policy payg_tier_pct_1 payg_tier_pct_2 payg_tier_pct_4 payg_tier_pct_8 payload_log prompt_unflag_protocols qoder_preserve_thinking queue_max_wait ratio_auto_calib refund_violation_pct register_enabled relay_credits_interval route_use_abilities self_use_mode signup_bonus site_name topup_bonus_percent ui_font_scale use_user_sources user_source_payout_percent workbuddy_drop_thinking",
		"avatar":     "avatar_ai_allow_private avatar_ai_hash_note",
		"cdn":        "cdn_ip_header cdn_mode cdn_trust_all cdn_trusted_cidrs",
		"moderation": "moderation_ai_context_runes moderation_ai_enabled moderation_ai_judge_timeout_ms moderation_ai_model_override moderation_ai_model_tier_max moderation_ai_model_tier_min moderation_auto_ban moderation_baseline moderation_block_min_weight moderation_circuit_ttl_min moderation_detectors moderation_key_ids moderation_level moderation_pack_baseline moderation_pack_source_ids moderation_refund_terms moderation_session_accumulation moderation_source_ids moderation_strict_uncovered moderation_tier_mask",
		"pay":        "pay_biz_line pay_notify_base pay_type",
		"plan":       "plan_anchor_offpeak_cached plan_anchor_offpeak_input plan_anchor_offpeak_output plan_anchor_peak_cached plan_anchor_peak_input plan_anchor_peak_output plan_base_unit plan_base_unit_balanced plan_base_unit_balanced_lite plan_base_unit_valley plan_bill_per_raw plan_cache_divisor plan_cache_hit plan_custom_max_fen plan_custom_min_fen plan_output_ratio plan_peak_share_override plan_tier_mult_1 plan_tier_mult_2 plan_tier_mult_4 plan_tier_mult_8",
		"risk":       "risk_auto_disable_key risk_events_enabled",
		"trae":       "trae_bridge_port trae_ide_version trae_plugin_version trae_prefer_light_effort",
		"user":       "user_auth_code_expire_minutes user_auth_code_max_attempts user_auth_code_rate_seconds user_auth_mail_from user_auth_mode user_auth_token_expire_hours",
	} {
		for _, key := range strings.Fields(keys) {
			Register(Spec{Key: key, Title: "使用原业务设置页编辑", Group: group, Kind: "string", Restricted: true, HotReload: true})
		}
	}
	for _, key := range strings.Fields("avatar_ai_prompt avatar_ai_url avatar_ai_key user_auth_remote_url user_auth_mail_api_url account_proxy_map proxy trae_app_id") {
		Register(Spec{Key: key, Group: "security", Kind: "string", Title: "专用页面管理", Restricted: true, Secret: true})
	}
}
