// 管理端请求日志明细行渲染：DB 行 → 前端契约字段。
//
// 从 adminlogs.go 拆出（原文件超 200 行、原 logRowsToMaps 函数超 50 行硬上限）。
package httpsrv

import "aiapigo/internal/app"

// logRowIPInfo 从查询行还原 IP 快照（用于判定「是否疑似套代理」）
//
// 只填三个 IP 字段：Via 是「认定方式」，日志页不展示，不必从库里反推
// （反推需要 settings，而这里只有行数据）。
func logRowIPInfo(row map[string]any) app.IPInfo {
	return app.IPInfo{
		Final:     strOf(row, "client_ip"),
		Direct:    strOf(row, "client_ip_direct"),
		Forwarded: strOf(row, "client_ip_forwarded"),
	}
}

// logRowsToMaps 把 request_logs 查询结果转成前端契约字段
//
// 诊断列（质量保障）必须全部下发：前端 admin-logs-diag.js 的「诊断」列读的就是
// upstream_model / trim_applied / attempt_count / response_state / protocol_findings 等。
func logRowsToMaps(rows []map[string]any) []map[string]any {
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, logRowToMap(row))
	}
	return list
}

// logRowToMap 单行 request_logs 记录 → 前端契约字段
func logRowToMap(row map[string]any) map[string]any {
	return map[string]any{
		"id":                appInt(row, "id"),
		"client_key_id":     app.IntPtrOf(row, "client_key_id"),
		"client_name":       strOf(row, "client_name"),
		"source_id":         app.IntPtrOf(row, "source_id"),
		"source_name":       strOf(row, "source_name"),
		"source_key_note":   strOf(row, "source_key_note"),
		"model":             strOf(row, "model"),
		"stream":            appInt(row, "stream"),
		"status":            appInt(row, "status"),
		"status_code":       appInt(row, "status_code"),
		"response_ms":       appInt(row, "response_ms"),
		"ttft_ms":           appInt(row, "ttft_ms"),
		"prompt_tokens":     appInt(row, "prompt_tokens"),
		"completion_tokens": appInt(row, "completion_tokens"),
		"cached_tokens":     appInt(row, "cached_tokens"),
		"cost":              floatOfAny(row["cost"]),
		"finish_reason":     strOf(row, "finish_reason"),
		"protocol_in":       strOf(row, "protocol_in"),
		"error_message":     strOf(row, "error_message"),
		// has_payload 认 payload_path（正常落盘）与 request_body（降级回写）两来源；
		// 只看前者会在落盘降级期间把「查看请求」按钮全部隐藏。
		"has_payload": app.BoolToIntVal(strOf(row, "payload_path") != "" ||
			intOfAny(row, "has_inline_body") == 1 ||
			intOfAny(row, "has_inline_err") == 1),
		"requested_at": strOf(row, "requested_at"),
		"created_at":   strOf(row, "created_at"),
		// ---- 质量保障诊断列（前端「诊断」列 + 明细弹窗依赖）----
		"upstream_model":         strOf(row, "upstream_model"),
		"messages_count":         appInt(row, "messages_count"),
		"prompt_chars":           appInt(row, "prompt_chars"),
		"prompt_chars_sent":      appInt(row, "prompt_chars_sent"),
		"trim_applied":           appInt(row, "trim_applied"),
		"trimmed_messages_count": appInt(row, "trimmed_messages_count"),
		"tools_count":            appInt(row, "tools_count"),
		"tool_calls_count":       appInt(row, "tool_calls_count"),
		"attempt_count":          appInt(row, "attempt_count"),
		"response_state":         strOf(row, "response_state"),
		"protocol_findings":      strOf(row, "protocol_findings"),
		"protocol_out":           strOf(row, "protocol_out"),
		"model_identity_changed": appInt(row, "model_identity_changed"),
		"identity_change_reason": strOf(row, "identity_change_reason"),
		"parameter_profile":      strOf(row, "parameter_profile"),
		"payload_path":           strOf(row, "payload_path"),
		// 三段绝对时间点：前端首列 title 用它区分「网络 / 上游 / 自身处理」耗时
		"recv_at": strOf(row, "recv_at"),
		"sent_at": strOf(row, "sent_at"),
		"resp_at": strOf(row, "resp_at"),
		// 请求来源 IP 三列（2026-12-11，见 app/clientip_info.go）：
		// client_ip 是最终认定（限速键同源），另外两列用于判断
		// 「他是套了代理还是真的从那个 IP 来」。
		// proxy_suspected 由后端算好下发：判据（代理头最左一跳 ≠ 最终 IP）
		// 只应有一处实现，前端再算一遍就会出现两套口径。
		"client_ip":           strOf(row, "client_ip"),
		"client_ip_direct":    strOf(row, "client_ip_direct"),
		"client_ip_forwarded": strOf(row, "client_ip_forwarded"),
		"proxy_suspected":     app.BoolToIntVal(logRowIPInfo(row).ProxySuspected()),
		// 会话溯源两列（2026-12-15）：前端「按会话折叠」的折叠键就是 session_fp，
		// 空串表示该次请求未能识别会话（探测请求 / 无 messages），前端归到「未识别会话」。
		"session_fp":        strOf(row, "session_fp"),
		"session_msg_count": appInt(row, "session_msg_count"),
	}
}
