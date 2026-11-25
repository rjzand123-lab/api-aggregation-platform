// 本文件由 prepare.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// toIntStrict 严格整型（只接受数值类型，字符串数字也接受，与 PHP 的 (int) 行为一致）
func toIntStrict(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		n := atoiSafe(x)
		return n, true
	}
	return 0, false
}

// ValidateMessages 校验消息数组
//
// 与 PHP v1/protocol-convert.php validate_messages 一致：
//   - 空 messages 但有 tools → 自动注入一条 system 消息（工具注册初始化）
//   - 空 messages 且无 tools → 400 invalid_request_error
//
// 返回 (错误信息, 状态码, 错误类型)；空串表示通过。
// 注意：会自动修改 body 的 messages 字段。
func ValidateMessages(body map[string]any) (string, int, string) {
	msgs, _ := body["messages"].([]any)
	if len(msgs) > 0 {
		return "", 0, ""
	}
	if tools, ok := body["tools"]; ok && tools != nil {
		if arr, ok := tools.([]any); ok && len(arr) > 0 {
			body["messages"] = []any{map[string]any{
				"role": "system", "content": "工具注册初始化",
			}}
			return "", 0, ""
		}
		// tools 是字典形态也算「有 tools」
		if m, ok := tools.(map[string]any); ok && len(m) > 0 {
			body["messages"] = []any{map[string]any{
				"role": "system", "content": "工具注册初始化",
			}}
			return "", 0, ""
		}
	}
	return "请求必须包含至少一条消息", 400, "invalid_request_error"
}

// EffectiveThinkingMode 导出版本：供 httpsrv 写参数档案用
func (a *App) EffectiveThinkingMode(src map[string]any, model string) int {
	return a.effectiveThinkingMode(src, model)
}
