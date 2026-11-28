// 豆包：OpenAI messages → 单段文本 prompt 的压平（从 doubao_body.go 拆出）。
//
// 豆包**不做历史回填**：每轮只发一条 message，整段对话历史必须由客户端
// 压进这一个 text_block.text。压平规则直接影响模型能否理解上下文。
package app

import "strings"

// doubaoFlattenMessages 把 OpenAI messages 压平成一段带角色前缀的纯文本
//
//	user      原样
//	其它      [role] 正文
//	tool      [tool result] <name>: <正文>
//	assistant 正文 + tool_calls 围栏
func doubaoFlattenMessages(msgs []any) string {
	parts := make([]string, 0, len(msgs))
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(m, "role")))
		text := doubaoMessageText(m["content"])

		switch role {
		case "user":
			if text != "" {
				parts = append(parts, text)
			}
		case "tool":
			name := strings.TrimSpace(strOf(m, "name"))
			if name == "" {
				name = "tool"
			}
			parts = append(parts, "[tool result] "+name+": "+text)
		case "assistant":
			var b strings.Builder
			if text != "" {
				b.WriteString("[assistant] ")
				b.WriteString(text)
			}
			if calls := doubaoToolCallsText(m["tool_calls"]); calls != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(calls)
			}
			if b.Len() > 0 {
				parts = append(parts, b.String())
			}
		default:
			if text != "" {
				parts = append(parts, "["+role+"] "+text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// doubaoMessageText 取 content 的文本形态（兼容 string 与分片数组）
func doubaoMessageText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		var b strings.Builder
		for _, item := range x {
			im, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t := strings.TrimSpace(strOf(im, "text")); t != "" {
				b.WriteString(t)
			}
		}
		return strings.TrimSpace(b.String())
	}
	return ""
}

// doubaoToolCallsText assistant 的 tool_calls → 围栏文本
//
// 豆包上游**忽略** OpenAI 的 tools 数组（实测），工具契约只能靠文本表达。
// 把历史里的调用记录写成可读围栏，至少让模型知道上轮调了什么、参数是什么。
func doubaoToolCallsText(v any) string {
	calls, ok := v.([]any)
	if !ok || len(calls) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("```doubao-tool\n")
	for _, c := range calls {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		fn, _ := cm["function"].(map[string]any)
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		b.WriteString(name)
		if args := strings.TrimSpace(strOf(fn, "arguments")); args != "" {
			b.WriteString(" ")
			b.WriteString(args)
		}
		b.WriteString("\n")
	}
	b.WriteString("```")
	return b.String()
}

// asSlice 类型断言成 []any（nil 安全）
func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}
