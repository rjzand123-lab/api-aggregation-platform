// Responses 协议顶层 input 的抽取：string 或「带 role/content 的对象数组」（2026-12-12）。
package app

// extraInputText 抽 Responses 协议的顶层 input：string，或带 role/content 的对象数组（与 risk/parse.go 对齐）。
// 单拎出来的理由：input 是整条会话而非一组参数，展开会把 role 等协议结构也扫进去。
func (e *moderationExtraExtractor) extraInputText(raw any, depth int) {
	if e.off || depth > moderationExtraMaxDepth {
		return
	}
	switch x := raw.(type) {
	case string:
		e.text(x, true)
	case []any:
		for _, item := range x {
			if e.off {
				return
			}
			m, ok := item.(map[string]any)
			if !ok {
				e.value(item, depth+1, true)
				continue
			}
			content, hasContent := m["content"]
			_, hasRole := m["role"]
			if !hasContent && !hasRole {
				// 不像对话项，按普通对象抽（可能只是 content part）
				e.mapValue(m, depth)
				continue
			}
			if !hasContent {
				continue
			}
			e.extraMessageContent(content, depth+1)
		}
	default:
		e.value(raw, depth, true)
	}
}

// extraMessageContent 抽一条消息的 content
//
// 字符串写一行；分块数组直接收 messageText 的折叠结果——它本身会给每块补换行，
// 这里不再额外处理，跨块拼词的问题在那里已经解决。
func (e *moderationExtraExtractor) extraMessageContent(content any, depth int) {
	switch x := content.(type) {
	case string:
		e.text(x, true)
	case []any:
		e.text(messageText(x), false)
	default:
		e.value(content, depth, false)
	}
}
