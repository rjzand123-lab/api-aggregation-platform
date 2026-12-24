// Qoder wire 报文构造：OpenAI chat 请求 → Qoder agent_chat_generation 载荷。
// 对齐 dsh-provider-qoder prepare/serialize 与 our-free-model protocol；
// 消息翻译、参数补全、任务身份说明见 wiki 卡片「Qoder 协议 wire 层」。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"
)

const (
	// qoderWireDefaultMaxTokens 客户端未给输出上限时的默认值（对齐插件 defaultMaxTokens 32768/32000）
	qoderWireDefaultMaxTokens = 32000
	// qoderWireTaskTTL 同一轮次任务身份保留时长
	qoderWireTaskTTL = 2 * time.Hour
	// qoderWireTaskMax 进程内任务表上限（超过淘汰最久未用）
	qoderWireTaskMax = 512
)

// qoderTaskEntry 一次 Qoder 会话任务的稳定身份（request_set_id / begin_at / 是否已发过）
type qoderTaskEntry struct {
	requestSetID string
	beginAtMs    int64
	sent         bool
	touched      time.Time
}

var qoderTaskStore = struct {
	mu sync.Mutex
	m  map[string]*qoderTaskEntry
}{m: map[string]*qoderTaskEntry{}}

// ---- 消息与工具翻译 ----

// qoderWireMessageText 取消息纯文本（兼容字符串与 OpenAI content parts）
func qoderWireMessageText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, raw := range c {
			p, ok := raw.(map[string]any)
			if !ok || strOf(p, "type") != "text" {
				continue
			}
			b.WriteString(strOf(p, "text"))
		}
		return b.String()
	}
	return ""
}

// qoderWireUserContent 拆用户消息为文本 + parts（无图用字符串，有图用 parts 数组）
func qoderWireUserContent(content any) (text string, parts []any, hasImage bool) {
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

// qoderWireIsJSONObject 判断字符串是否为合法 JSON 对象
func qoderWireIsJSONObject(s string) bool {
	var v map[string]any
	return json.Unmarshal([]byte(s), &v) == nil && v != nil
}

// qoderWireSanitizeArgs tool_calls.arguments 必须是合法 JSON 对象字符串，否则 "{}"
func qoderWireSanitizeArgs(raw any) string {
	switch a := raw.(type) {
	case string:
		if t := strings.TrimSpace(a); qoderWireIsJSONObject(t) {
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

// qoderWireToolCalls 归一 assistant.tool_calls（补 id、校验函数名与参数）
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
		name := strings.TrimSpace(firstNonEmptyStr(fn, "name"))
		if name == "" {
			name = "tool_name_missing"
		}
		id := strings.TrimSpace(strOf(c, "id"))
		if id == "" {
			id = fmt.Sprintf("call_%d", i+1)
		}
		out = append(out, map[string]any{
			"id":   id,
			"type": "function",
			"function": map[string]any{
				"name":      name,
				"arguments": qoderWireSanitizeArgs(fn["arguments"]),
			},
		})
	}
	return out
}

// qoderWireMessages OpenAI messages → Qoder wire 消息 + system 部件 + 末条用户文本
func qoderWireMessages(messages []any, preserveThinking bool) (out []any, systemParts []any, lastUser string) {
	out = make([]any, 0, len(messages)+1)
	systemParts = []any{}
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(m, "role")))
		switch role {
		case "system", "developer":
			text := qoderWireMessageText(m["content"])
			if strings.TrimSpace(text) == "" {
				continue
			}
			out = append(out, map[string]any{"role": "system", "content": text})
			systemParts = append(systemParts, map[string]any{"type": "text", "text": text})
		case "user":
			text, parts, hasImage := qoderWireUserContent(m["content"])
			if !hasImage && strings.TrimSpace(text) == "" {
				continue
			}
			if !hasImage {
				lastUser = text
				out = append(out, map[string]any{"role": "user", "content": text})
			} else {
				lastUser = text
				out = append(out, map[string]any{"role": "user", "content": parts})
			}
		case "assistant":
			text := qoderWireMessageText(m["content"])
			reasoning := strings.TrimSpace(strOf(m, "reasoning_content"))
			calls := qoderWireToolCalls(m["tool_calls"])
			keepReasoning := preserveThinking && reasoning != ""
			if text == "" && len(calls) == 0 && !keepReasoning {
				continue
			}
			// content 绝不能是 null：上游会因此丢弃该 assistant 消息，
			// 后续 role:"tool" 就变成「不是任何 tool_calls 的响应」而被拒。
			content := text
			if content == "" {
				content = " "
			}
			msg := map[string]any{"role": "assistant", "content": content}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			if keepReasoning {
				msg["reasoning_content"] = reasoning
			}
			out = append(out, msg)
		case "tool":
			text := qoderWireMessageText(m["content"])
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

// qoderWireTools 工具目录 → Qoder wire（对齐插件 translateTools：键名固定为 type/function）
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

// qoderWireParams 组装 parameters 与 is_reasoning
func qoderWireParams(a *App, src map[string]any, body map[string]any, modelKey string) (map[string]any, bool) {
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
		maxTok = qoderWireDefaultMaxTokens
	}
	if maxOut > 0 && maxTok > maxOut {
		maxTok = maxOut
	}
	effort := strings.ToLower(strings.TrimSpace(strOf(body, "reasoning_effort")))
	validEffort := false
	for _, e := range qoderEfforts {
		if e == effort {
			validEffort = true
			break
		}
	}
	if !validEffort {
		effort = ""
	}
	reasoning := false
	if effort != "" {
		reasoning = true
	} else if b, ok := body["enable_thinking"].(bool); ok && b {
		reasoning = true
	} else if th, ok := body["thinking"].(map[string]any); ok && strOf(th, "type") == "enabled" {
		reasoning = true
	}
	ctxLen := firstInt(body, "context_length", "context_window_tokens")
	if ctxLen <= 0 {
		ctxLen = ctxWin
	}
	params := map[string]any{"enable_thinking": reasoning, "max_tokens": maxTok}
	if effort != "" {
		params["reasoning_effort"] = effort
	}
	if ctxLen > 0 {
		params["context_length"] = ctxLen
	}
	if v, ok := toFloat(body["temperature"]); ok {
		params["temperature"] = v
	}
	return params, reasoning
}

// ---- 会话与任务身份 ----

// qoderWireShortSessionKey 短对话的稳定会话键（首个 system + 首条 user 文本）
func qoderWireShortSessionKey(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	var sys, firstUser string
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch strings.ToLower(strOf(m, "role")) {
		case "system", "developer":
			sys += qoderWireMessageText(m["content"]) + "\x00"
		case "user":
			if firstUser == "" {
				firstUser = qoderWireMessageText(m["content"])
			}
		}
	}
	if sys == "" && firstUser == "" {
		return ""
	}
	return "short:" + sys + "\x00" + firstUser
}

// qoderWireSessionID session_id：sha256(machineId:uid:会话指纹) 十六进制（稳定 UUID 形状的会话键）
func qoderWireSessionID(c *QoderCredential, body map[string]any) string {
	fp := SessionFingerprint(map[string]string{}, body)
	if fp == "" {
		// 短对话（信息量不足）指纹为空：退回「首个 system + 首条 user」哈希，
		// 保证同一对话 session_id 稳定，不每轮新开会话。
		fp = qoderWireShortSessionKey(body)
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

// qoderTaskHint 同一用户轮次提示：最后一条 user 消息的位置与文本
func qoderTaskHint(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	idx, text := -1, ""
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]any)
		if ok && strings.EqualFold(strOf(m, "role"), "user") {
			idx = i
			text = qoderWireMessageText(m["content"])
			break
		}
	}
	raw, _ := json.Marshal([]any{idx, text})
	h := fnv.New64a()
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// qoderTaskIdentity 取本轮任务的 request_set_id / begin_at / stage
func qoderTaskIdentity(sessionID string, body map[string]any) (requestSetID string, beginAt int64, stage string) {
	key := sessionID + "\x00" + qoderTaskHint(body)
	now := time.Now()
	qoderTaskStore.mu.Lock()
	defer qoderTaskStore.mu.Unlock()
	if e, ok := qoderTaskStore.m[key]; ok && now.Sub(e.touched) < qoderWireTaskTTL {
		e.touched = now
		stage = "start"
		if e.sent {
			stage = "processing"
		}
		e.sent = true
		return e.requestSetID, e.beginAtMs, stage
	}
	// 清理过期/超额，再建新任务
	for k, e := range qoderTaskStore.m {
		if now.Sub(e.touched) >= qoderWireTaskTTL {
			delete(qoderTaskStore.m, k)
		}
	}
	for len(qoderTaskStore.m) >= qoderWireTaskMax {
		var oldestKey string
		var oldest time.Time
		for k, e := range qoderTaskStore.m {
			if oldestKey == "" || e.touched.Before(oldest) {
				oldestKey, oldest = k, e.touched
			}
		}
		delete(qoderTaskStore.m, oldestKey)
	}
	e := &qoderTaskEntry{requestSetID: QoderUUID4(), beginAtMs: nowMs(), sent: true, touched: now}
	qoderTaskStore.m[key] = e
	return e.requestSetID, e.beginAtMs, "start"
}

// qoderTaskBeginBySetID 复用既有 request_set_id 时找回 begin_at（找不到用当前时间）
func qoderTaskBeginBySetID(setID string) int64 {
	qoderTaskStore.mu.Lock()
	defer qoderTaskStore.mu.Unlock()
	for _, e := range qoderTaskStore.m {
		if e.requestSetID == setID {
			e.sent = true
			e.touched = time.Now()
			return e.beginAtMs
		}
	}
	return nowMs()
}

// ---- 载荷组装 ----

// qoderWirePayload 组装完整 Qoder 请求载荷
func qoderWirePayload(a *App, src map[string]any, c *QoderCredential, body map[string]any,
	modelKey, reuseRequestSetID, region string) map[string]any {

	messages, _ := body["messages"].([]any)
	preserveThinking := true
	if a != nil {
		preserveThinking = a.qoderPreserveThinking()
	}
	wireMsgs, sysParts, lastUser := qoderWireMessages(messages, preserveThinking)
	params, reasoning := qoderWireParams(a, src, body, modelKey)
	sessionID := qoderWireSessionID(c, body)
	rid := QoderUUID4()
	requestSetID, beginAt, stage := "", nowMs(), "start"
	if reuse := strings.TrimSpace(reuseRequestSetID); reuse != "" {
		requestSetID = reuse
		beginAt = qoderTaskBeginBySetID(reuse)
		stage = "processing"
	} else {
		requestSetID, beginAt, stage = qoderTaskIdentity(sessionID, body)
	}
	tools := []any{}
	if rawTools, ok := body["tools"].([]any); ok {
		tools = qoderWireTools(rawTools)
	}
	reg := NormalizeQoderRegion(region)
	return map[string]any{
		"request_id":     rid,
		"request_set_id": requestSetID,
		"chat_record_id": rid,
		"session_id":     sessionID,
		"stream":         true,
		"chat_task":      "FREE_INPUT",
		"is_reply":       true,
		"is_retry":       false,
		"source":         1,
		"version":        "3",
		"agent_id":       "agent_common",
		"task_id":        "common",
		"session_type":   qoderSessionTypeFor(reg),
		"code_language":  "",
		"chat_prompt":    "",
		"image_urls":     nil,
		"aliyun_user_type": "",
		"system":         sysParts,
		"messages":       wireMsgs,
		"tools":          tools,
		"parameters":     params,
		"chat_context":   qoderChatContext(modelKey, lastUser, reasoning),
		"model_config": map[string]any{
			"key":               modelKey,
			"is_reasoning":      reasoning,
			"max_output_tokens": params["max_tokens"],
			"source":            "system",
		},
		"business": map[string]any{
			"product":   "cli",
			"version":   QoderCosyVersion,
			"type":      "agent",
			"stage":     stage,
			"id":        requestSetID,
			"model_key": modelKey,
			"name":      TruncRunes(strings.TrimSpace(lastUser), 10),
			"begin_at":  beginAt,
		},
	}
}
