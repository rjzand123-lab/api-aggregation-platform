// Gemini CLI 消息/工具/响应转换（protocol=gemini-cli 专用）。
//
// 三块内容：
//  1. OpenAI chat messages → Gemini 原生 contents（含 systemInstruction 抽取）
//  2. OpenAI tools → Gemini functionDeclarations（JSON Schema 白名单清洗）
//  3. Code Assist 响应/SSE → OpenAI chat 形状
//
// 对齐 PHP common/geminicli-{messages,tools,response,stream}.php。
//
// 转换规则照抄参考实现 justlovemaki/AIClient2API：
//
//	system/developer → systemInstruction.parts[].text
//	user            → {role:'user', parts:[{text} | {inlineData:{mimeType,data}}]}
//	assistant       → {role:'model', parts:[{text} | {functionCall:{name,args,id}}]}
//	tool            → {role:'user', parts:[{functionResponse:{name,response:{result}}}]}
//
// 已知边界：只接受 data: 形式的图片（inlineData），http(s) 图片 URL 不下发
// （上游要求内联字节，抓取外链属于另一件事）。
package app

import (
	"encoding/json"
	"strings"
)

// GeminiContents 转换结果
type GeminiContents struct {
	Contents          []any          `json:"contents"`
	SystemInstruction map[string]any `json:"systemInstruction,omitempty"`
}

// GeminiContentParts 单条 content（字符串或 OpenAI 多模态数组）→ Gemini parts
func GeminiContentParts(content any) []any {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []any{map[string]any{"text": c}}
	case []any:
		parts := make([]any, 0, len(c))
		for _, raw := range c {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ := strOf(item, "type")
			if typ == "text" || typ == "input_text" {
				if txt, ok := item["text"].(string); ok && txt != "" {
					parts = append(parts, map[string]any{"text": txt})
				}
				continue
			}
			if typ != "image_url" && typ != "input_image" {
				continue
			}
			urlStr := ""
			switch v := item["image_url"].(type) {
			case string:
				urlStr = v
			case map[string]any:
				urlStr = strOf(v, "url")
			}
			if urlStr == "" {
				if s, ok := item["url"].(string); ok {
					urlStr = s
				}
			}
			if !strings.HasPrefix(urlStr, "data:") {
				continue // 外链图片不支持内联
			}
			comma := strings.Index(urlStr, ",")
			if comma < 0 {
				continue
			}
			header := urlStr[5:comma]
			semi := strings.Index(header, ";")
			mime := header
			if semi >= 0 {
				mime = header[:semi]
			}
			if mime == "" {
				continue
			}
			parts = append(parts, map[string]any{
				"inlineData": map[string]any{"mimeType": mime, "data": urlStr[comma+1:]},
			})
		}
		return parts
	}
	return nil
}

// geminiToolCallParts assistant 的 tool_calls → functionCall parts
// （Gemini 侧 args 是对象，不是字符串）
func geminiToolCallParts(msg map[string]any, names map[string]string) []any {
	calls, ok := msg["tool_calls"].([]any)
	if !ok {
		return nil
	}
	parts := make([]any, 0, len(calls))
	for _, raw := range calls {
		tc, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if typ := strOf(tc, "type"); typ != "" && typ != "function" {
			continue
		}
		fn, _ := tc["function"].(map[string]any)
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		var args any = map[string]any{}
		switch v := fn["arguments"].(type) {
		case string:
			var decoded any
			if json.Unmarshal([]byte(v), &decoded) == nil {
				if m, ok := decoded.(map[string]any); ok {
					args = m
				}
			}
		case map[string]any:
			args = v
		}
		call := map[string]any{"name": name, "args": args}
		if id := strings.TrimSpace(strOf(tc, "id")); id != "" {
			call["id"] = id
			names[id] = name
		}
		parts = append(parts, map[string]any{"functionCall": call})
	}
	return parts
}

// geminiToolResultParts tool 角色消息 → functionResponse parts
// （名字靠前面 assistant 的 tool_calls 回填）
func geminiToolResultParts(msg map[string]any, names map[string]string) []any {
	id := strings.TrimSpace(strOf(msg, "tool_call_id"))
	name := ""
	if id != "" {
		name = names[id]
	}
	if name == "" {
		name = strings.TrimSpace(strOf(msg, "name"))
	}
	if name == "" {
		name = "tool"
	}
	content := ""
	switch v := msg["content"].(type) {
	case string:
		content = v
	case nil:
		content = ""
	default:
		if b, err := json.Marshal(v); err == nil {
			content = string(b)
		}
	}
	return []any{map[string]any{
		"functionResponse": map[string]any{
			"name":     name,
			"response": map[string]any{"result": content},
		},
	}}
}
