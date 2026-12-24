// Qoder 对话请求组装：OpenAI chat 请求体 → Qoder agent_chat_generation 载荷。
// 行为对齐 dsh-provider-qoder：消息翻译、轮次身份（request_set_id 复用）、
// 参数只带 max_tokens / context_length / reasoning_effort。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"strings"
	"sync"
	"time"
)

const (
	// qoderDefaultMaxTokens 缺省输出上限
	qoderDefaultMaxTokens = 32000
	// qoderTurnTTL 同一轮身份保留时长
	qoderTurnTTL = 2 * time.Hour
	// qoderTurnMax 进程内轮次表上限
	qoderTurnMax = 512
)

// ---- 消息与工具翻译 ----

// qoderMsgText 取消息纯文本（字符串或 content parts）
func qoderMsgText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, raw := range c {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if strOf(p, "type") == "text" {
				b.WriteString(strOf(p, "text"))
			}
		}
		return b.String()
	}
	return ""
}

// qoderIsJSONObject 判断字符串是否为合法 JSON 对象
func qoderIsJSONObject(s string) bool {
	var v map[string]any
	return json.Unmarshal([]byte(s), &v) == nil && v != nil
}

// qoderSanitizeArgs tool_calls.arguments 必须是合法 JSON 对象字符串，否则 "{}"
func qoderSanitizeArgs(raw any) string {
	switch a := raw.(type) {
	case string:
		if t := strings.TrimSpace(a); qoderIsJSONObject(t) {
			return t
		}
		return "{}"
	case map[string]any:
		if b, err := json.Marshal(a); err == nil {
			return string(b)
		}
	}
	return "{}"
}

// qoderWireToolCalls 归一 assistant.tool_calls（补 id、校验名称与参数）
func qoderWireToolCalls(raw any) []any {
	list, _ := raw.([]any)
	out := make([]any, 0, len(list))
	for i, item := range list {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fn := c
		if f, ok := c["function"].(map[string]any); ok {
			fn = f
		}
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			name = "tool_name_missing"
		}
		id := strings.TrimSpace(strOf(c, "id"))
		if id == "" {
			id = "call_" + Itoa(i+1)
		}
		out = append(out, map[string]any{
			"id":   id,
			"type": "function",
			"function": map[string]any{
				"name":      name,
				"arguments": qoderSanitizeArgs(fn["arguments"]),
			},
		})
	}
	return out
}

// qoderWireContent 用户消息内容：无图用字符串，有图用 parts 数组
func qoderWireContent(content any) (text string, parts []any, hasImage bool) {
	switch c := content.(type) {
	case string:
		return c, nil, false
	case []any:
		var b strings.Builder
		for _, raw := range c {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			switch strOf(p, "type") {
			case "text":
				t := strOf(p, "text")
				b.WriteString(t)
				parts = append(parts, map[string]any{"type": "text", "text": t})
			case "image_url":
				hasImage = true
				parts = append(parts, map[string]any{"type": "image_url", "image_url": p["image_url"]})
			}
		}
		return b.String(), parts, hasImage
	}
	return "", nil, false
}

// qoderWireMessages OpenAI messages → Qoder wire 消息 + system 部件 + 末条用户文本
func qoderWireMessages(messages []any) (out []any, systemParts []any, lastUser string) {
	out = make([]any, 0, len(messages))
	systemParts = []any{}
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(m, "role")))
		switch role {
		case "system", "developer":
			text := qoderMsgText(m["content"])
			if strings.TrimSpace(text) == "" {
				continue
			}
			out = append(out, map[string]any{"role": "system", "content": text})
			systemParts = append(systemParts, map[string]any{"type": "text", "text": text})
		case "user":
			text, parts, hasImage := qoderWireContent(m["content"])
			if !hasImage && strings.TrimSpace(text) == "" {
				continue
			}
			lastUser = text
			if hasImage {
				out = append(out, map[string]any{"role": "user", "content": parts})
			} else {
				out = append(out, map[string]any{"role": "user", "content": text})
			}
		case "assistant":
			text := qoderMsgText(m["content"])
			reasoning := strings.TrimSpace(strOf(m, "reasoning_content"))
			calls := qoderWireToolCalls(m["tool_calls"])
			if text == "" && len(calls) == 0 && reasoning == "" {
				continue
			}
			// content 绝不能是 null：上游会丢弃该 assistant 消息，
			// 后续 role:"tool" 就被拒为「不是任何 tool_calls 的响应」。
			content := text
			if content == "" {
				content = " "
			}
			msg := map[string]any{"role": "assistant", "content": content}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			if reasoning != "" {
				msg["reasoning_content"] = reasoning
			}
			out = append(out, msg)
		case "tool":
			text := qoderMsgText(m["content"])
			if text == "" {
				text = "(no output)"
			}
			out = append(out, map[string]any{
				"role":         "tool",
				"tool_call_id": strings.TrimSpace(strOf(m, "tool_call_id")),
				"content":      text,
			})
		}
	}
	return out, systemParts, lastUser
}

// qoderWireTools 工具目录 → Qoder wire（键名固定 type/function）
func qoderWireTools(tools []any) []any {
	out := make([]any, 0, len(tools))
	for _, raw := range tools {
		t, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fn := t
		if f, ok := t["function"].(map[string]any); ok {
			fn = f
		}
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		params := fn["parameters"]
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": strOf(fn, "description"),
				"parameters":  params,
			},
		})
	}
	return out
}

// ---- 参数与模型配置 ----

// qoderWireParams 组装 parameters 与是否推理
//
// parameters 只带 max_tokens / context_length / reasoning_effort 三项
// （对齐插件：不带 enable_thinking / temperature，上游不认）。
func qoderWireParams(a *App, src map[string]any, body map[string]any, modelKey string) (params map[string]any, reasoning bool) {
	maxOut, ctxWin := 0, 0
	if a != nil && src != nil {
		if mm := a.ModelMetaAll()[intOf(src, "id")][modelKey]; mm != nil {
			if mm.MaxOutputTokens != nil {
				maxOut = *mm.MaxOutputTokens
			}
			if mm.ContextWindow != nil {
				ctxWin = *mm.ContextWindow
			}
		}
	}
	maxTok := firstInt(body, "max_completion_tokens", "max_tokens", "max_output_tokens")
	if maxTok <= 0 {
		maxTok = qoderDefaultMaxTokens
	}
	// 按插件口径：模型输出上限缺省 32000，请求值不得超过该上限
	if maxOut <= 0 {
		maxOut = qoderDefaultMaxTokens
	}
	if maxTok > maxOut {
		maxTok = maxOut
	}
	effort := strings.ToLower(strings.TrimSpace(strOf(body, "reasoning_effort")))
	if effort != "" && !qoderValidEffort(effort) {
		effort = ""
	}
	reasoning = effort != ""
	if !reasoning {
		if b, ok := body["enable_thinking"].(bool); ok && b {
			reasoning = true
		} else if th, ok := body["thinking"].(map[string]any); ok && strOf(th, "type") == "enabled" {
			reasoning = true
		}
	}
	ctxLen := firstInt(body, "context_length", "context_window_tokens")
	if ctxLen <= 0 {
		ctxLen = ctxWin
	}
	params = map[string]any{"max_tokens": maxTok}
	if ctxLen > 0 {
		params["context_length"] = ctxLen
	}
	if effort != "" {
		params["reasoning_effort"] = effort
	}
	return params, reasoning
}

// qoderValidEffort 合法思考档位
func qoderValidEffort(e string) bool {
	switch e {
	case "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

// ---- 轮次身份（request_set_id / business.id / begin_at） ----

// qoderTurnEntry 一轮订阅者请求的稳定身份
type qoderTurnEntry struct {
	requestSetID string
	beginAtMs    int64
	sent         bool
	touched      time.Time
}

var qoderTurnStore = struct {
	mu sync.Mutex
	m  map[string]*qoderTurnEntry
}{m: map[string]*qoderTurnEntry{}}

// qoderTurnHint 轮次边界提示：最后一条 user 消息位置 + 文本 + 模型
func qoderTurnHint(body map[string]any, modelKey string) string {
	msgs, _ := body["messages"].([]any)
	idx, text := -1, ""
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]any)
		if ok && strings.EqualFold(strOf(m, "role"), "user") {
			idx = i
			text = qoderMsgText(m["content"])
			break
		}
	}
	raw, _ := json.Marshal([]any{idx, text, modelKey})
	h := fnv.New64a()
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// qoderSessionID 会话指纹：sha256(machineId:uid:会话指纹) 的 UUID 形状
func qoderSessionID(c *QoderCredential, body map[string]any) string {
	fp := SessionFingerprint(map[string]string{}, body)
	if fp == "" {
		fp = qoderShortSessionKey(body)
	}
	if fp == "" {
		return QoderUUID4()
	}
	if c == nil {
		fp = "qoder:" + fp
	} else {
		fp = strings.TrimSpace(c.MachineID) + ":" + strings.TrimSpace(c.UID) + ":" + fp
	}
	sum := sha256.Sum256([]byte(fp))
	h := hex.EncodeToString(sum[:16])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// qoderShortSessionKey 短对话（指纹为空）的稳定会话键：首 system + 首 user
func qoderShortSessionKey(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	var sys, firstUser string
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch strings.ToLower(strOf(m, "role")) {
		case "system", "developer":
			sys += qoderMsgText(m["content"]) + "\x00"
		case "user":
			if firstUser == "" {
				firstUser = qoderMsgText(m["content"])
			}
		}
	}
	if sys == "" && firstUser == "" {
		return ""
	}
	return "short:" + sys + "\x00" + firstUser
}

// qoderTurnIdentity 取本轮请求身份；同一会话+同一轮提示（或沿用 reuseSetID）复用
func qoderTurnIdentity(sessionID, hint, reuseSetID string) (requestSetID string, beginAt int64, stage string) {
	now := time.Now()
	qoderTurnStore.mu.Lock()
	defer qoderTurnStore.mu.Unlock()
	if reuse := strings.TrimSpace(reuseSetID); reuse != "" {
		for _, e := range qoderTurnStore.m {
			if e.requestSetID == reuse {
				e.sent = true
				e.touched = now
				return reuse, e.beginAtMs, "processing"
			}
		}
		return reuse, nowMs(), "processing"
	}
	key := sessionID + "\x00" + hint
	if e, ok := qoderTurnStore.m[key]; ok && now.Sub(e.touched) < qoderTurnTTL {
		e.touched = now
		stage = "start"
		if e.sent {
			stage = "processing"
		}
		e.sent = true
		return e.requestSetID, e.beginAtMs, stage
	}
	// 清理过期与超额
	for k, e := range qoderTurnStore.m {
		if now.Sub(e.touched) >= qoderTurnTTL {
			delete(qoderTurnStore.m, k)
		}
	}
	for len(qoderTurnStore.m) >= qoderTurnMax {
		var oldestKey string
		var oldest time.Time
		for k, e := range qoderTurnStore.m {
			if oldestKey == "" || e.touched.Before(oldest) {
				oldestKey, oldest = k, e.touched
			}
		}
		delete(qoderTurnStore.m, oldestKey)
	}
	e := &qoderTurnEntry{requestSetID: QoderUUID4(), beginAtMs: nowMs(), sent: true, touched: now}
	qoderTurnStore.m[key] = e
	return e.requestSetID, e.beginAtMs, "start"
}

// qoderChatContext 组装 chat_context 块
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

// qoderWirePayload 组装完整 Qoder 请求载荷
func qoderWirePayload(a *App, src map[string]any, c *QoderCredential, body map[string]any, modelKey string) map[string]any {
	messages, _ := body["messages"].([]any)
	wireMsgs, sysParts, lastUser := qoderWireMessages(messages)
	params, reasoning := qoderWireParams(a, src, body, modelKey)
	sessionID := qoderSessionID(c, body)
	hint := qoderTurnHint(body, modelKey)
	requestSetID, beginAt, stage := qoderTurnIdentity(sessionID, hint, "")
	rid := QoderUUID4()
	tools := []any{}
	if rawTools, ok := body["tools"].([]any); ok {
		tools = qoderWireTools(rawTools)
	}
	return map[string]any{
		"request_id":       rid,
		"request_set_id":   requestSetID,
		"chat_record_id":   requestSetID,
		"session_id":       sessionID,
		"stream":           true,
		"chat_task":        QoderChatTask,
		"is_reply":         true,
		"is_retry":         false,
		"source":           1,
		"version":          "3",
		"session_type":     QoderSessionType,
		"agent_id":         QoderAgentID,
		"task_id":          "common",
		"code_language":    "",
		"chat_prompt":      "",
		"image_urls":       nil,
		"aliyun_user_type": "",
		"system":           sysParts,
		"messages":         wireMsgs,
		"tools":            tools,
		"parameters":       params,
		"chat_context":     qoderChatContext(modelKey, lastUser, reasoning),
		"model_config": map[string]any{
			"key":               modelKey,
			"is_reasoning":      reasoning,
			"max_output_tokens": params["max_tokens"],
			"source":            "system",
		},
		"business": map[string]any{
			"product":   "cli",
			"version":   QoderVersion,
			"type":      "agent",
			"stage":     stage,
			"id":        requestSetID,
			"model_key": modelKey,
			"name":      TruncRunes(strings.TrimSpace(lastUser), 10),
			"begin_at":  beginAt,
		},
	}
}
