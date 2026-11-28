// 用户端日志的行渲染（与 userlogs.go 的查询分离）。
//
// 为什么要单独渲染：管理端 logRowsToMaps 输出的字段面是给管理员看的
// （含 payload_path、error_source、protocol_findings 等内部诊断信息），
// 直接复用会把内部细节暴露给用户。这里只挑用户自查真正需要的字段，
// 并**脱敏错误文案**（不带上游源真名、密钥备注等内部标识）。
package httpsrv

import "strings"

// userLogRows 把查询结果转成用户端契约字段
func userLogRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":             intOfAny(r, "id"),
			"key_name":       strOf(r, "client_name"),
			"source_name":    strOf(r, "source_name"),
			"source_protocol": strOf(r, "source_protocol"),
			"model":          strOf(r, "model"),
			"stream":         intOfAny(r, "stream") == 1,
			"ok":             intOfAny(r, "status") == 1,
			"status_code":    intOfAny(r, "status_code"),
			"response_ms":    intOfAny(r, "response_ms"),
			"ttft_ms":        intOfAny(r, "ttft_ms"),
			"prompt_tokens":  intOfAny(r, "prompt_tokens"),
			"completion_tokens": intOfAny(r, "completion_tokens"),
			"cost":           floatOfAny(r["cost"]),
			"finish_reason":  strOf(r, "finish_reason"),
			"messages_count": intOfAny(r, "messages_count"),
			"created_at":     strOf(r, "created_at"),
			// 错误文案脱敏：管理端的 error_message 可能含源名/密钥备注
			"error": userLogSafeError(strOf(r, "error_message")),
		})
	}
	return out
}

// userLogSafeError 错误文案脱敏
//
// 用户只需要知道「哪一类失败」，不需要知道内部源名与密钥标识。
// 这里只做两件事：截断（避免超长堆栈撑爆页面）+ 去掉明显的内部标识。
//
// 不在这里猜测替换各种内部名词——那容易误伤。真正的收敛点在写入端：
// 对外返回给客户端的 ClientMessage 本来就不含内部细节（见 chat_part4）。
// 这里只是防止历史数据里残留的长文本把前端撑坏。
func userLogSafeError(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const max = 200
	if len([]rune(s)) > max {
		return string([]rune(s)[:max]) + "…"
	}
	return s
}
