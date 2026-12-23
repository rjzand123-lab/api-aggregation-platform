// Qoder 凭据生命周期与请求构造（protocol=qoder 专用）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// qoderOpenAPIHeaders OpenAPI 平面公共头（PAT 交换 / 刷新）
func qoderOpenAPIHeaders() []HeaderKV {
	return []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", "qoder/" + QoderCosyVersion},
		{"Cosy-Version", QoderOpenAPIVersion},
		{"Cosy-ClientType", QoderOpenAPIClientType},
		{"Cosy-MachineOS", QoderMachineOS()},
	}
}

// qoderHTTP 发一次 OpenAPI 请求（不抛异常）
func (a *App) qoderHTTP(endpoint string, headers []HeaderKV, body string, method string) (int, string, error) {
	var payload []byte
	if method == "POST" {
		payload = []byte(body)
	}
	res := a.probeHTTP(method, endpoint, headers, payload, 20*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// qoderFetchUID userinfo：普通 Bearer 即可（COSY 签名需要 uid，而这一步就是为了拿 uid）
func (a *App) qoderFetchUID(token string, region ...string) string {
	reg := NormalizeQoderRegion(firstOr(region))
	httpCode, body, err := a.qoderHTTP(qoderOpenAPIBase(reg)+"/api/v1/userinfo", []HeaderKV{
		{"Authorization", "Bearer " + token},
		{"Accept", "application/json"},
		{"User-Agent", "qoder/" + QoderCosyVersion},
		{"Cosy-Version", QoderCosyVersion},
		{"Cosy-ClientType", QoderCosyClientType},
		{"Cosy-MachineOS", QoderMachineOS()},
	}, "", "GET")
	if err != nil || httpCode < 200 || httpCode >= 300 {
		return ""
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return ""
	}
	return strings.TrimSpace(strOf(j, "id"))
}

// QoderExchangeResult PAT 交换结果
type QoderExchangeResult struct {
	OK         bool
	Error      string
	Credential *QoderCredential
}

// QoderExchangePAT PAT → jobToken 交换，并补齐 uid / machineId
func (a *App) QoderExchangePAT(pat string, region ...string) QoderExchangeResult {
	pat = strings.TrimSpace(pat)
	if !qoderValidatePAT(pat) {
		return QoderExchangeResult{Error: "PAT 格式不正确：应为 pt- 开头的令牌"}
	}
	reg := NormalizeQoderRegion(firstOr(region))
	reqBody, _ := json.Marshal(map[string]any{"personal_token": pat})
	httpCode, body, err := a.qoderHTTP(qoderOpenAPIBase(reg)+"/api/v1/jobToken/exchange", qoderOpenAPIHeaders(), string(reqBody), "POST")
	if err != nil {
		return QoderExchangeResult{Error: "连不上 Qoder OpenAPI，请检查服务器网络"}
	}
	if httpCode == 401 || httpCode == 403 {
		return QoderExchangeResult{Error: "PAT 被拒绝（可能已吊销或填错）"}
	}
	if httpCode < 200 || httpCode >= 300 {
		return QoderExchangeResult{Error: "PAT 交换失败（上游 HTTP " + strconv.Itoa(httpCode) + "）"}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return QoderExchangeResult{Error: "PAT 交换没有返回 token（PAT 可能无效）"}
	}
	token := strings.TrimSpace(strOf(j, "token"))
	if token == "" {
		return QoderExchangeResult{Error: "PAT 交换没有返回 token（PAT 可能无效）"}
	}
	uid := a.qoderFetchUID(token, reg)
	if uid == "" {
		return QoderExchangeResult{Error: "无法读取 Qoder 账号信息（uid），PAT 可能已失效"}
	}
	return QoderExchangeResult{OK: true, Credential: &QoderCredential{
		Token:        token,
		RefreshToken: strings.TrimSpace(strOf(j, "refresh_token")),
		UID:          uid,
		MachineID:    QoderUUID4(),
		ExpiresAtMs:  qoderTokenExpiry(j),
		PAT:          pat,
		Region:       reg,
	}}
}

// qoderRefreshToken 用 refresh_token 换新 token；失败返回 nil
func (a *App) qoderRefreshToken(c *QoderCredential) *QoderCredential {
	rt := strings.TrimSpace(c.RefreshToken)
	if rt == "" {
		return nil
	}
	reqBody, _ := json.Marshal(map[string]any{"refresh_token": rt})
	httpCode, body, err := a.qoderHTTP(qoderOpenAPIBase(QoderRegion(c))+"/api/v1/jobToken/refresh", qoderOpenAPIHeaders(), string(reqBody), "POST")
	if err != nil || httpCode < 200 || httpCode >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil
	}
	token := strings.TrimSpace(strOf(j, "token"))
	if token == "" {
		return nil
	}
	rt2 := firstNonEmptyStr(j, "refreshToken", "refresh_token")
	if rt2 == "" {
		rt2 = rt
	}
	return &QoderCredential{
		Token:        token,
		RefreshToken: rt2,
		UID:          c.UID,
		MachineID:    c.MachineID,
		ExpiresAtMs:  qoderTokenExpiry(j),
		PAT:          c.PAT,
		Region:       c.Region,
	}
}

// qoderRefreshAndPersist 续期并回写（Redis 短锁防并发轮换失效）
//
// 续期失败回落 PAT 重换。
func (a *App) qoderRefreshAndPersist(c *QoderCredential, sourceKeyID int) *QoderCredential {
	if sourceKeyID <= 0 {
		return a.qoderRefreshToken(c)
	}
	lockKey := "qoder_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		return nil // 其它进程正在续期，本次用原 token
	}
	a.Redis.Expire(lockKey, qoderRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh := a.qoderRefreshToken(c)
	if fresh == nil && c.PAT != "" {
		if ex := a.QoderExchangePAT(c.PAT, c.Region); ex.OK {
			fresh = ex.Credential
		}
	}
	if fresh == nil {
		return nil
	}
	if fresh.ExpiresAtMs <= 0 {
		fresh.ExpiresAtMs = nowMs() + 3600000
	}
	if enc, eerr := a.KeyEncrypt(QoderSerializeCredential(fresh)); eerr == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
	}
	return fresh
}

// ---- 合并自 qoder_part2.go ----

// 本文件由 qoder.go 按职责拆分而来（原文件超 200 行硬上限）。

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
	// 上下文档位：客户端显式给 context_length（token）就透传给上游，
	// 对应官方插件 parameters.context_length / model_config.context_config。
	if cl := firstInt(body, "context_length", "context_window_tokens"); cl > 0 {
		params["context_length"] = cl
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
func qoderBusinessBlock(rid, prompt, modelKey string) map[string]any {
	return map[string]any{
		"product":   "cli",
		"version":   QoderCosyVersion,
		"type":      "agent",
		"stage":     "start",
		"id":        rid,
		"model_key": modelKey,
		"name":      TruncRunes(strings.TrimSpace(prompt), 10),
		"begin_at":  nowMs(),
	}
}

// QoderPayload OpenAI chat 请求体 → Qoder agent_chat_generation 载荷
//
// reuseRequestSetID 非空时沿用原 request_set_id（排队重试用），request_id 换新。
func QoderPayload(body map[string]any, modelKey string, region ...string) map[string]any {
	return qoderPayloadWithSetID(body, modelKey, "", region...)
}

// qoderPayloadWithSetID 同 QoderPayload，但可沿用指定 request_set_id（排队重试用）。
func qoderPayloadWithSetID(body map[string]any, modelKey, reuseRequestSetID string, region ...string) map[string]any {
	messages, _ := body["messages"].([]any)
	prompt := qoderLastUserText(messages)
	rid := QoderUUID4()
	setID := rid
	if strings.TrimSpace(reuseRequestSetID) != "" {
		setID = reuseRequestSetID
	}
	params := qoderParameters(body)
	reasoning := false
	if b, ok := params["enable_thinking"].(bool); ok {
		reasoning = b
	}
	reg := NormalizeQoderRegion(firstOr(region))
	payload := map[string]any{
		"request_id":     rid,
		"request_set_id": setID,
		"chat_record_id": rid,
		// 会话内稳定：客户端会话头/请求体带会话标识时按它派生 UUID 形状，
		// 否则按 system+首条 user 内容派生，避免每个请求都变成新会话。
		"session_id":       qoderSessionID(body),
		"stream":           true,
		"chat_task":        "FREE_INPUT",
		"is_reply":         true,
		"is_retry":         false,
		"source":           1,
		"version":          "3",
		"agent_id":         "agent_common",
		"task_id":          "common",
		"session_type":     qoderSessionTypeFor(reg),
		"code_language":    "",
		"chat_prompt":      "",
		"image_urls":       nil,
		"aliyun_user_type": "",
		"system":           qoderSystemBlock(messages),
		"messages":         messages,
		"tools":            []any{},
		"parameters":       params,
		"chat_context":     qoderChatContext(modelKey, prompt, reasoning),
		"model_config": map[string]any{
			"key": modelKey, "is_reasoning": reasoning,
			"max_output_tokens": params["max_tokens"], "source": "system",
		},
		"business": qoderBusinessBlock(rid, prompt, modelKey),
	}
	if tools, ok := body["tools"].([]any); ok {
		payload["tools"] = qoderWireTools(tools)
	}
	// 上下文档位：显式指定 context_length 时标成默认档位（官方插件按
	// model_config.context_config 标 is_default，使上游按该档位计费/限额）。
	if cl, ok := params["context_length"]; ok {
		if mc, ok := payload["model_config"].(map[string]any); ok {
			mc["context_config"] = map[string]any{
				"tier": map[string]any{"token_count": cl, "is_default": true},
			}
		}
	}
	return payload
}

// qoderSessionID 会话内稳定的 Qoder session_id（UUID 形状）。
//
// 官方插件按 [identityScope, userId, sessionId] 做 HMAC 派生；这里用网关已有的
// 会话指纹（显式会话头/请求体会话字段/system+首条 user），再把 32 位 hex
// 拼成 UUID 形状，避免每个请求都新开一个上游会话（上游无法识别多轮上下文）。
func qoderSessionID(body map[string]any) string {
	fp := SessionFingerprint(map[string]string{}, body)
	if fp == "" {
		return QoderUUID4()
	}
	if len(fp) >= 32 {
		return fp[0:8] + "-" + fp[8:12] + "-" + fp[12:16] + "-" + fp[16:20] + "-" + fp[20:32]
	}
	return QoderUUID4()
}

// qoderSystemBlock 官方 wire 把 system 消息单独提成 [{type:text,text:...}]。
func qoderSystemBlock(messages []any) []any {
	out := []any{}
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok || strOf(m, "role") != "system" {
			continue
		}
		if text, ok := m["content"].(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, map[string]any{"type": "text", "text": text})
		}
	}
	return out
}

// qoderWireTools 官方 translateTools：把 namespace/平铺工具统一成 function 形状。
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
		name := strOf(fn, "name")
		if name == "" {
			continue
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": name, "description": strOf(fn, "description"),
				"parameters": fn["parameters"],
			},
		})
	}
	return out
}

// ---- 合并自 qoder_part3.go ----

// 本文件由 qoder.go 按职责拆分而来（原文件超 200 行硬上限）。

// QoderBuildRequest 构造 Qoder 对话请求
//
// URL 用源 base_url（缺省走官方 chat 路径）。payload 是 Encode=1 编码后的裸字节，
// 签名覆盖的也是这份编码结果。
func (a *App) QoderBuildRequest(src map[string]any, c *QoderCredential, body map[string]any) (*UpstreamRequest, error) {
	body = a.qoderPrepareBody(body)
	rawURL := strings.TrimSpace(strOf(src, "base_url"))
	if rawURL == "" {
		rawURL = qoderGatewayBase(QoderRegion(c)) + QoderChatPath
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	payload := qoderPayloadWithSetID(body, model, strOf(src, "_qoder_request_set_id"), QoderRegion(c))
	jsonBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("qoder: 请求体编码失败（可能含非法 UTF-8）: %w", err)
	}
	encoded := []byte(QoderEncodeBody(string(jsonBody)))

	headers, err := QoderCosyHeaders(encoded, rawURL, c)
	if err != nil {
		return nil, err
	}
	rid := strings.TrimSpace(strOf(payload, "request_id"))
	sid := strings.TrimSpace(strOf(payload, "session_id"))
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", "text/event-stream"},
		HeaderKV{"User-Agent", "qoder/" + QoderCosyVersion},
		HeaderKV{"Cache-Control", "no-cache"},
		HeaderKV{"Connection", "keep-alive"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"X-Model-Key", model},
		HeaderKV{"X-Model-Source", "system"},
		HeaderKV{"X-Request-Id", rid},
		HeaderKV{"X-Session-ID", sid},
	)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: rawURL, Headers: headers, Payload: encoded}, nil
}

// QoderQueueMeta 排队等待需要的请求身份（request_set_id / model_key / queue_type）
type QoderQueueMeta struct {
	RequestSetID string
	ModelKey     string
	QueueType    string
}

// QoderExtractQueueMeta 从排队错误文本里取 queueType（上游三层信封里带）
func QoderExtractQueueMeta(text string) QoderQueueMeta {
	low := strings.ToLower(unescapeJSONText(text))
	meta := QoderQueueMeta{}
	if m := queueTypeRe.FindStringSubmatch(low); len(m) == 2 {
		meta.QueueType = m[1]
	}
	if m := queueModelKeyRe.FindStringSubmatch(low); len(m) == 2 {
		meta.ModelKey = m[1]
	}
	return meta
}


// ---------------------------------------------------------------- 目录

// QoderNum 宽松取数字：数字或数字串都认
func qoderNum(v any) (float64, bool) {
	if f, ok := toFloat(v); ok {
		return f, true
	}
	if s, ok := v.(string); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// qoderBool 宽松取布尔：bool / 1 / "1" 认，其余 false（不猜）
func qoderBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case float64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	case int64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	case string:
		if x == "1" {
			return true, true
		}
		if x == "0" {
			return false, true
		}
	}
	return false, false
}

// qoderContextWindow 上下文窗口：优先 context_config 里最大的 token_count，其次 max_input_tokens
func qoderContextWindow(m map[string]any) int {
	best := 0
	if cfg, ok := m["context_config"].([]any); ok {
		for _, raw := range cfg {
			w, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if n, ok := qoderNum(w["token_count"]); ok && int(n) > best {
				best = int(n)
			}
		}
	}
	if best > 0 {
		return best
	}
	if n, ok := qoderNum(m["max_input_tokens"]); ok {
		return int(n)
	}
	return 0
}

// qoderNormalizeModels 归一 chat[] 条目
//
// 倍率取 price_factor（界面按 n× 显示），视觉只信 is_vl，思考只信 is_reasoning
// —— 不按模型名猜。
func qoderNormalizeModels(chat []any) []map[string]any {
	out := make([]map[string]any, 0, len(chat))
	for _, raw := range chat {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if enabled, known := qoderBool(m["enable"]); known && !enabled {
			continue
		}
		id := strings.TrimSpace(firstNonEmptyStr(m, "key", "model_key"))
		if id == "" {
			continue
		}
		name := firstNonEmptyStr(m, "display_name", "name")
		if name == "" {
			name = id
		}
		var multiplier any
		if f, ok := qoderNum(m["price_factor"]); ok {
			multiplier = f
		}
		vision, _ := qoderBool(m["is_vl"])
		reasoning, _ := qoderBool(m["is_reasoning"])
		maxTokens := 0
		if n, ok := qoderNum(m["max_output_tokens"]); ok {
			maxTokens = int(n)
		}
		out = append(out, map[string]any{
			"id":              id,
			"name":            name,
			"vision":          vision,
			"multiplier":      multiplier,
			"reasoning":       reasoning,
			"context_window":  qoderContextWindow(m),
			"context_options": qoderContextOptions(m),
			"max_tokens":      maxTokens,
		})
	}
	return out
}

// qoderContextOptions 模型目录里的上下文档位（context_config 的 key → token_count/is_default）
func qoderContextOptions(m map[string]any) map[string]any {
	cfg, ok := m["context_config"].(map[string]any)
	if !ok {
		return nil
	}
	out := map[string]any{}
	for key, raw := range cfg {
		w, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		n, ok := qoderNum(w["token_count"])
		if !ok || n <= 0 {
			continue
		}
		entry := map[string]any{"token_count": int(n)}
		if b, ok := qoderBool(w["is_default"]); ok {
			entry["is_default"] = b
		}
		out[key] = entry
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ---- 合并自 qoder_part4.go ----

// 本文件由 qoder.go 按职责拆分而来（原文件超 200 行硬上限）。

// QoderProbeModels 从 Qoder 拉一次模型目录
func (a *App) QoderProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	rawURL := QoderGateway + QoderModelPath
	c := a.QoderResolveCredential(key, keyID)
	if c == nil || c.Token == "" || c.UID == "" {
		return IFlowProbeResult{URL: rawURL, Error: "凭据无法解析（缺少 token 或 uid），请重新登录 Qoder"}
	}
	rawURL = qoderGatewayBase(QoderRegion(c)) + QoderModelPath
	headers, err := QoderCosyHeaders(nil, rawURL, c)
	if err != nil {
		return IFlowProbeResult{URL: rawURL, Error: "生成 Qoder 签名失败：" + err.Error()}
	}
	headers = append(headers,
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"User-Agent", "qoder/" + QoderCosyVersion},
		HeaderKV{"Cosy-Version", QoderCosyVersion},
		HeaderKV{"Cosy-ClientType", QoderCosyClientType},
		HeaderKV{"Cosy-MachineOS", QoderMachineOS()},
	)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))

	res := a.probeHTTP("GET", rawURL, headers, nil, 30*time.Second)
	if res.Err != nil {
		return IFlowProbeResult{URL: rawURL, Error: "请求失败：" + res.Err.Error()}
	}
	body := string(res.Body)
	if res.HTTP < 200 || res.HTTP >= 300 {
		brief := TruncRunes(strings.Join(strings.Fields(body), " "), 160)
		msg := "HTTP " + strconv.Itoa(res.HTTP) + "：无法获取模型目录"
		if brief != "" {
			msg += "（" + brief + "）"
		}
		return IFlowProbeResult{URL: rawURL, Error: msg}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return IFlowProbeResult{URL: rawURL, Error: "响应不是 Qoder 模型目录（无 chat 数组）"}
	}
	chat, ok := j["chat"].([]any)
	if !ok {
		return IFlowProbeResult{URL: rawURL, Error: "响应不是 Qoder 模型目录（无 chat 数组）"}
	}
	models := qoderNormalizeModels(chat)
	if len(models) == 0 {
		return IFlowProbeResult{URL: rawURL, Error: "目录里没有可用模型（可能凭据失效或客户端版本过旧）"}
	}
	return IFlowProbeResult{OK: true, Models: models, URL: rawURL, Count: len(models), Source: "upstream"}
}
