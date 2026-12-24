// Qoder 对话请求组装：OpenAI chat 请求体 → Qoder agent_chat_generation 载荷。
// 行为对齐 OFM qoder 插件：app 客户端身份、消息 parts 结构、轮次身份
// （request_set_id 复用）、parameters 带 enable_thinking，并对 system 提示做
// 客户端身份兼容改写（上游会对含 DeepSeek Harness 身份句的请求排队 10605）。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"regexp"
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

// qoderUnflagRules 与 OFM autoclaw unflag() 同口径：上游会对部分客户端身份句排队，
// 改写 system/developer 文本后再发。只作用于 system/developer，不改用户内容。
var qoderUnflagRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)You are an AI agent,?\s+powered by DeepSeek\s+Harness\.?`), "You are an AI agent powered by a local coding harness."},
	{regexp.MustCompile(`(?i)\bDeepSeek\s+Harness\b`), "DeepSeek"},
	{regexp.MustCompile(`(?i)You are Claude Code`), "You are the Claude Code CLI"},
	{regexp.MustCompile(`(?i)You are Codex`), "You are the Codex agent"},
	{regexp.MustCompile(`(?i)Codex CLI`), "Codex command-line tool"},
	{regexp.MustCompile(`(?i)You are opencode`), "You are the opencode agent"},
	{regexp.MustCompile(`(?i)You are Cursor`), "You are the Cursor agent"},
	{regexp.MustCompile(`(?i)You are Cline`), "You are the Cline agent"},
	{regexp.MustCompile(`(?i)You are Qwen Code`), "You are the Qwen Code agent"},
	{regexp.MustCompile(`(?i)You are ZCode`), "You are the ZCode agent"},
	{regexp.MustCompile(`(?i)This conversation is powered by GLM-([\w-]+(?:\.[\w-]+)*)`), "This conversation is powered by the GLM-$1 model"},
	{regexp.MustCompile(`(?i)powered by the model GLM-([\w-]+(?:\.[\w-]+)*)(\s*\[[\w-]+\])?`), "powered by the GLM-$1 model"},
}

// qoderUnflagSystem 改写 system/developer 文本里的客户端身份句
func qoderUnflagSystem(s string) string {
	for _, r := range qoderUnflagRules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}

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

// qoderWireParts 把 OpenAI content 转成 Qoder parts 数组（OFM parts() 同口径）
func qoderWireParts(content any) []any {
	out := []any{}
	switch c := content.(type) {
	case string:
		if c != "" {
			out = append(out, map[string]any{"type": "text", "text": c})
		}
	case []any:
		for _, raw := range c {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			switch strOf(p, "type") {
			case "text":
				out = append(out, map[string]any{"type": "text", "text": strOf(p, "text")})
			case "image_url":
				iu := p["image_url"]
				if s, ok := iu.(string); ok {
					iu = map[string]any{"url": s}
				}
				out = append(out, map[string]any{"type": "image_url", "image_url": iu})
			}
		}
	}
	return out
}

// qoderCloneParts 复制 parts 数组（避免 cache_control / contents 共享引用）
func qoderCloneParts(parts []any) []any {
	out := make([]any, 0, len(parts))
	for _, raw := range parts {
		if m, ok := raw.(map[string]any); ok {
			out = append(out, copyMap(m))
			continue
		}
		out = append(out, raw)
	}
	return out
}

// qoderWireMessages OpenAI messages → Qoder wire 消息 + system 部件 + 末条用户文本
// 对齐 OFM protocol.mjs：system 合并成固定前缀的一条 system 消息；user/assistant 用
// parts 数组（user 额外带 contents）；最后一条 user 末段带 cache_control；tool 结果
// 按 open tool_calls 匹配。
func qoderWireMessages(messages []any, modelKey string) (out []any, systemParts []any, lastUser string) {
	sysTexts := []string{}
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(m, "role")))
		if role != "system" && role != "developer" {
			continue
		}
		for _, p := range qoderWireParts(m["content"]) {
			pm, ok := p.(map[string]any)
			if ok && strOf(pm, "type") == "text" {
				sysTexts = append(sysTexts, strOf(pm, "text"))
			}
		}
	}
	sysText := "You are a Qoder agent. Use the instructions below and the tools available to you to assist the user."
	if sys := qoderUnflagSystem(strings.Join(sysTexts, "\n\n")); sys != "" {
		sysText += "\n\n" + sys
	}
	systemParts = []any{map[string]any{"type": "text", "text": sysText}}
	out = []any{map[string]any{"role": "system", "content": qoderCloneParts(systemParts)}}
	open := []string{}
	reserved := map[string]bool{}
	pendingImages := []any{}
	flushImages := func() {
		if len(pendingImages) == 0 {
			return
		}
		parts := qoderCloneParts(pendingImages)
		out = append(out, map[string]any{"role": "user", "content": parts, "contents": qoderCloneParts(parts)})
		pendingImages = []any{}
	}
	for pos, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(m, "role")))
		if role == "system" || role == "developer" {
			continue
		}
		if role != "user" && role != "assistant" && role != "tool" {
			continue
		}
		if role != "tool" {
			flushImages()
		}
		if role == "user" {
			open = nil
		}
		parts := qoderWireParts(m["content"])
		if role == "assistant" {
			if callsRaw, ok := m["tool_calls"].([]any); ok && len(callsRaw) > 0 {
				calls := make([]any, 0, len(callsRaw))
				ids := make([]string, 0, len(callsRaw))
				for i, cr := range callsRaw {
					cm, ok := cr.(map[string]any)
					if !ok {
						continue
					}
					nc := copyMap(cm)
					id := strings.TrimSpace(strOf(cm, "id"))
					if id == "" {
						id = "call_" + Itoa(pos) + "_" + Itoa(i)
					}
					nc["id"] = id
					calls = append(calls, nc)
					ids = append(ids, id)
				}
				open = ids
				reserved = map[string]bool{}
				for i := pos + 1; i < len(messages); i++ {
					nm, ok := messages[i].(map[string]any)
					if !ok || !strings.EqualFold(strOf(nm, "role"), "tool") {
						break
					}
					tid := strings.TrimSpace(strOf(nm, "tool_call_id"))
					for _, oid := range open {
						if oid == tid {
							reserved[tid] = true
						}
					}
				}
				textParts := []string{}
				for _, p := range parts {
					if pm, ok := p.(map[string]any); ok && strOf(pm, "type") == "text" {
						textParts = append(textParts, strOf(pm, "text"))
					}
				}
				content := strings.Join(textParts, "\n")
				if content == "" {
					lower := strings.ToLower(modelKey)
					if strings.Contains(lower, "kimi") || strings.Contains(lower, "kmodel") {
						content = " "
					}
				}
				msg := map[string]any{"role": "assistant", "content": content}
				if rc := strings.TrimSpace(strOf(m, "reasoning_content")); rc != "" {
					msg["reasoning_content"] = rc
				}
				if len(calls) > 0 {
					msg["tool_calls"] = calls
				}
				out = append(out, msg)
				continue
			}
		}
		if role == "tool" {
			tid := strings.TrimSpace(strOf(m, "tool_call_id"))
			at := -1
			for i, oid := range open {
				if oid == tid {
					at = i
					break
				}
			}
			if at < 0 {
				for i, oid := range open {
					if !reserved[oid] {
						at = i
						break
					}
				}
			}
			id := ""
			if at >= 0 {
				id = open[at]
				open = append(open[:at], open[at+1:]...)
			}
			images := []any{}
			textParts := []string{}
			for _, p := range parts {
				pm, ok := p.(map[string]any)
				if !ok {
					continue
				}
				switch strOf(pm, "type") {
				case "image_url":
					images = append(images, pm)
				case "text":
					textParts = append(textParts, strOf(pm, "text"))
				}
			}
			text := strings.Join(textParts, "\n")
			if id != "" {
				if len(images) > 0 {
					pendingImages = append(pendingImages, images...)
				}
				content := text
				if content == "" {
					if len(images) > 0 {
						content = "(The tool image follows.)"
					} else {
						content = "(no output)"
					}
				}
				out = append(out, map[string]any{"role": "tool", "tool_call_id": id, "content": content})
			} else {
				pendingImages = append(pendingImages, map[string]any{"type": "text", "text": "Tool result: " + text})
				pendingImages = append(pendingImages, images...)
			}
			continue
		}
		if role == "user" {
			lastUser = qoderMsgText(m["content"])
		}
		msg := map[string]any{"role": role, "content": parts}
		if role == "user" {
			msg["contents"] = qoderCloneParts(parts)
		}
		out = append(out, msg)
		if role == "assistant" {
			open = nil
		}
	}
	flushImages()
	if len(out) > 0 {
		if last, ok := out[len(out)-1].(map[string]any); ok && strOf(last, "role") == "user" {
			if parts, ok := last["content"].([]any); ok && len(parts) > 0 {
				if lp, ok := parts[len(parts)-1].(map[string]any); ok {
					lp["cache_control"] = map[string]any{"type": "ephemeral"}
				}
				last["contents"] = qoderCloneParts(parts)
			}
		}
	}
	return out, systemParts, lastUser
}

// qoderWireTools 工具目录 → Qoder wire（保留 function 原字段，缺参数兜底空对象）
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
		if strings.TrimSpace(strOf(fn, "name")) == "" {
			continue
		}
		nf := copyMap(fn)
		if nf["parameters"] == nil {
			nf["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{"type": "function", "function": nf})
	}
	return out
}

// ---- 参数与模型配置 ----

// qoderModelMeta 取模型元数据（nil 表示未知）
func qoderModelMeta(a *App, src map[string]any, modelKey string) *ModelMeta {
	if a == nil || src == nil {
		return nil
	}
	return a.ModelMetaAll()[intOf(src, "id")][modelKey]
}

// qoderWireParams 组装 parameters 与是否推理
//
// 对齐 OFM protocol.mjs：parameters 始终带 enable_thinking，另带 max_tokens /
// context_length / reasoning_effort（effort 为 none 时不下发）。
func qoderWireParams(a *App, src map[string]any, body map[string]any, modelKey string) (params map[string]any, reasoning bool) {
	maxOut, ctxWin := 0, 0
	if mm := qoderModelMeta(a, src, modelKey); mm != nil {
		if mm.MaxOutputTokens != nil {
			maxOut = *mm.MaxOutputTokens
		}
		if mm.ContextWindow != nil {
			ctxWin = *mm.ContextWindow
		}
	}
	budget := firstInt(body, "max_completion_tokens", "max_tokens", "max_output_tokens")
	if budget <= 0 {
		budget = qoderDefaultMaxTokens
	}
	// 按插件口径：模型输出上限缺省 32000，请求值不得超过该上限
	if maxOut <= 0 {
		maxOut = qoderDefaultMaxTokens
	}
	maxTok := budget
	if maxTok > maxOut {
		maxTok = maxOut
	}
	effort := strings.ToLower(strings.TrimSpace(strOf(body, "reasoning_effort")))
	if effort != "" && effort != "none" && !qoderValidEffort(effort) {
		effort = ""
	}
	reasoning = effort != "" && effort != "none"
	if !reasoning && effort == "" {
		if b, ok := body["enable_thinking"].(bool); ok && b {
			reasoning = true
		} else if th, ok := body["thinking"].(map[string]any); ok && strOf(th, "type") == "enabled" {
			reasoning = true
		}
	}
	ctxLen := ctxWin
	if ctxLen <= 0 {
		ctxLen = firstInt(body, "context_length", "context_window_tokens")
	}
	params = map[string]any{
		"max_tokens":      maxTok,
		"enable_thinking": reasoning,
	}
	if ctxLen > 0 {
		params["context_length"] = ctxLen
	}
	if effort != "" && effort != "none" {
		params["reasoning_effort"] = effort
	}
	return params, reasoning
}

// qoderValidEffort 合法思考档位（OFM rank 顺序）
func qoderValidEffort(e string) bool {
	switch e {
	case "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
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

// qoderTurnHint 轮次边界提示：最后一条 user 消息位置 + 原始 content（OFM taskHint 同口径）
func qoderTurnHint(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	idx := -1
	var content any
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]any)
		if ok && strings.EqualFold(strOf(m, "role"), "user") {
			idx = i
			content = m["content"]
			break
		}
	}
	raw, _ := json.Marshal([]any{idx, content})
	h := fnv.New64a()
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// qoderSessionID 会话指纹：sha256(machineId:uid:会话指纹) 的 64 位 hex（OFM 同口径）
func qoderSessionID(c *QoderCredential, body map[string]any) string {
	fp := SessionFingerprint(map[string]string{}, body)
	if fp == "" {
		fp = qoderShortSessionKey(body)
	}
	if fp == "" {
		fp = QoderUUID4()
	}
	if c == nil {
		fp = "qoder:" + fp
	} else {
		fp = strings.TrimSpace(c.MachineID) + ":" + strings.TrimSpace(c.UID) + ":" + fp
	}
	sum := sha256.Sum256([]byte(fp))
	return hex.EncodeToString(sum[:])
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

// qoderWirePayload 组装完整 Qoder 请求载荷
func qoderWirePayload(a *App, src map[string]any, c *QoderCredential, body map[string]any, modelKey string) map[string]any {
	messages, _ := body["messages"].([]any)
	wireMsgs, sysParts, _ := qoderWireMessages(messages, modelKey)
	params, reasoning := qoderWireParams(a, src, body, modelKey)
	sessionID := qoderSessionID(c, body)
	hint := qoderTurnHint(body)
	requestSetID, beginAt, stage := qoderTurnIdentity(sessionID, hint, "")
	rid := QoderUUID4()
	tools := []any{}
	if tc, ok := body["tool_choice"].(string); ok && tc == "none" {
		tools = []any{}
	} else if rawTools, ok := body["tools"].([]any); ok {
		tools = qoderWireTools(rawTools)
	}
	mm := qoderModelMeta(a, src, modelKey)
	isVL := false
	ctxWin := 0
	if mm != nil {
		isVL = mm.Vision != 0
		if mm.ContextWindow != nil {
			ctxWin = *mm.ContextWindow
		}
	}
	maxInput := ctxWin
	if maxInput <= 0 {
		maxInput = 200000
	}
	modelConfig := map[string]any{
		"key":              modelKey,
		"display_name":     modelKey,
		"format":           "openai",
		"is_vl":            isVL,
		"is_reasoning":     reasoning,
		"source":           "system",
		"max_input_tokens": maxInput,
		"model":            "",
		"api_key":          "",
		"url":              "",
	}
	return map[string]any{
		"request_id":       rid,
		"request_set_id":   requestSetID,
		"chat_record_id":   rid,
		"session_id":       sessionID,
		"stream":           true,
		"chat_task":        QoderChatTask,
		"is_reply":         true,
		"is_retry":         false,
		"source":           1,
		"version":          "3",
		"aliyun_user_type": "",
		"parameters":       params,
		"business": map[string]any{
			"product":   QoderBusinessProduct,
			"version":   QoderCosyVersion,
			"type":      "agent",
			"id":        requestSetID,
			"begin_at":  beginAt,
			"stage":     stage,
			"model_key": modelKey,
		},
		"agent_id":     QoderAgentID,
		"task_id":      "common",
		"session_type": QoderSessionType,
		"model_config": modelConfig,
		"system":       sysParts,
		"messages":     wireMsgs,
		"tools":        tools,
	}
}
