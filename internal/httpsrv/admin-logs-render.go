// 管理端请求日志明细行渲染：DB 行 → 前端契约字段。
//
// 从 adminlogs.go 拆出（原文件超 200 行、原 logRowsToMaps 函数超 50 行硬上限）。
package httpsrv

import "aiapigo/internal/app"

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
		// has_payload 决定列表里是否出现「查看请求」按钮。
		//
		// 两个来源都要认（2026-11-23 修复）：载荷正常落盘时正文在文件里、
		// 库里只有 payload_path；但**落盘降级**时正文会回写 request_body 列
		// （超 2MB 还拆到 request_payload_parts）。旧实现只看 payload_path，
		// 于是降级期间（磁盘满/权限问题）所有请求的按钮集体消失，
		// 明明库里有正文却打不开——这也是「有的能看有的不能看」的成因之一。
		"has_payload": app.BoolToIntVal(strOf(row, "payload_path") != "" ||
			intOfAny(row, "has_inline_body") == 1),
		"requested_at": strOf(row, "requested_at"),
		"created_at":   strOf(row, "created_at"),
		// ---- 质量保障诊断列（前端「诊断」列 + 明细弹窗依赖）----
		"upstream_model":         strOf(row, "upstream_model"),
		"messages_count":         appInt(row, "messages_count"),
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
	}
}
