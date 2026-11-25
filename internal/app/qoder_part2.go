// 本文件由 qoder.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// QoderResolveCredential 取本次请求可用凭据（必要时先续期）；解析失败返回 nil
func (a *App) QoderResolveCredential(plainKey string, sourceKeyID int) *QoderCredential {
	c := QoderParseCredential(plainKey)
	if c == nil {
		return nil
	}
	if !QoderNeedsRefresh(c) {
		return c
	}
	if fresh := a.qoderRefreshAndPersist(c, sourceKeyID); fresh != nil {
		return fresh
	}
	return c
}

// ---------------------------------------------------------------- 请求构造

// qoderEfforts 合法思考档位（上游对未知值回 400，只认这几档）
var qoderEfforts = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// qoderLastUserText 从最后一轮 user 消息提取纯文本（chat_context.originalContent 用）
func qoderLastUserText(messages []any) string {
	for i := len(messages) - 1; i >= 0; i-- {
		msg, ok := messages[i].(map[string]any)
		if !ok || strOf(msg, "role") != "user" {
			continue
		}
		switch c := msg["content"].(type) {
		case string:
			return c
		case []any:
			parts := make([]string, 0, len(c))
			for _, raw := range c {
				p, ok := raw.(map[string]any)
				if ok && strOf(p, "type") == "text" {
					parts = append(parts, strOf(p, "text"))
				}
			}
			return strings.Join(parts, "\n")
		}
		return ""
	}
	return ""
}

// qoderParameters 上游 parameters 块：思考开关 / max_tokens / temperature / 档位
func qoderParameters(body map[string]any) map[string]any {
	params := map[string]any{"enable_thinking": false}
	if max := firstInt(body, "max_tokens", "max_completion_tokens"); max > 0 {
		params["max_tokens"] = max
	}
	if v, ok := toFloat(body["temperature"]); ok {
		params["temperature"] = v
	}
	effort := strings.ToLower(strings.TrimSpace(strOf(body, "reasoning_effort")))
	matched := false
	for _, e := range qoderEfforts {
		if e == effort {
			matched = true
			break
		}
	}
	if matched {
		params["enable_thinking"] = true
		params["reasoning_effort"] = effort
	} else if b, ok := body["enable_thinking"].(bool); ok && b {
		params["enable_thinking"] = true
	}
	return params
}

// qoderChatContext 组装 chat_context 块（客户端用来展示「这轮问了什么」）
func qoderChatContext(modelKey, prompt string, reasoning bool) map[string]any {
	return map[string]any{
		"chatPrompt": "",
		"imageUrls":  nil,
		"extra": map[string]any{
			"context":         []any{},
			"modelConfig":     map[string]any{"key": modelKey, "is_reasoning": reasoning},
			"originalContent": prompt,
		},
		"features": []any{},
		"text":     prompt,
	}
}

// qoderBusinessBlock 组装 business 块
func qoderBusinessBlock(rid, prompt string) map[string]any {
	return map[string]any{
		"product":  "cli",
		"version":  "1.0.0",
		"type":     "agent",
		"stage":    "start",
		"id":       rid,
		"name":     truncateString(prompt, 30),
		"begin_at": nowMs(),
	}
}

// QoderPayload OpenAI chat 请求体 → Qoder agent_chat_generation 载荷
func QoderPayload(body map[string]any, modelKey string) map[string]any {
	messages, _ := body["messages"].([]any)
	prompt := qoderLastUserText(messages)
	rid := QoderUUID4()
	params := qoderParameters(body)
	reasoning := false
	if b, ok := params["enable_thinking"].(bool); ok {
		reasoning = b
	}
	payload := map[string]any{
		"request_id":       rid,
		"request_set_id":   rid,
		"chat_record_id":   rid,
		"session_id":       QoderUUID4(),
		"stream":           true,
		"chat_task":        "FREE_INPUT",
		"is_reply":         true,
		"is_retry":         false,
		"source":           1,
		"version":          "3",
		"agent_id":         "agent_common",
		"task_id":          "common",
		"session_type":     QoderSessionType,
		"code_language":    "",
		"chat_prompt":      "",
		"image_urls":       nil,
		"aliyun_user_type": "",
		"system":           "",
		"messages":         messages,
		"tools":            []any{},
		"parameters":       params,
		"chat_context":     qoderChatContext(modelKey, prompt, reasoning),
		"model_config":     map[string]any{"key": modelKey, "source": "system"},
		"business":         qoderBusinessBlock(rid, prompt),
	}
	if tools, ok := body["tools"].([]any); ok {
		payload["tools"] = tools
	}
	if tc, ok := body["tool_choice"]; ok {
		payload["tool_choice"] = tc
	}
	return payload
}
