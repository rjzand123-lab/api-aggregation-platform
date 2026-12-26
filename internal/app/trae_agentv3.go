// Trae agent-v3（create_agent_task）通道：资格校验、请求体加密、身份头与入口。
//
// 协议事实（端点、头部名、AES-256-GCM 参数、内置派生密钥）来自对上游客户端的
// 公开抓包记录；本文件的函数拆分、命名与错误文案由本项目自行编写。
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// traeA3BaseKeyHex create_agent_task 请求体加密的内置基础密钥（协议常量）。
const traeA3BaseKeyHex = "6195f24ca4d430f8a4833de7db8dac37d148a084e7464a351ffa68585c16b955"

// TraeA3Meta 响应侧翻译与日志解密所需的元信息。
type TraeA3Meta struct {
	// Allowed 工具白名单（用于 client_ 前缀还原与 run_mcp 解包）
	Allowed map[string]bool
	// Pin / RequestedAt 是请求体加密时的 salt 与 AAD（对应请求头
	// X-Request-Pin / X-Requested-At），供请求日志落盘时解出明文。
	Pin         string
	RequestedAt string
}

// traeA3Ineligible 检查当前凭据与请求能否走 agent-v3；返回空串表示可以。
func (a *App) traeA3Ineligible(cred, body map[string]any) string {
	if cred == nil {
		return "缺少 Trae 凭据"
	}
	if traeIsIntlCredential(cred) || traeIsEnterpriseGateway(strOf(cred, "gateway")) {
		return "agent-v3 仅支持 CN 个人版凭据，国际版/企业版已不支持"
	}
	if strings.TrimSpace(strOf(cred, "userId")) == "" || strings.TrimSpace(a.traeDeviceID(cred)) == "" {
		return "Trae 凭据缺少 userId 或设备号"
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return "messages 不能为空"
	}
	if traeA3HasCurrentImage(msgs) {
		return "agent-v3 不支持当前轮带图（旧通道已移除）"
	}
	return ""
}

// traeRequestedEffortOf 客户端思考表达 → 档位请求（旧/新通道共用）。
// 统一收拢 reasoning_effort、reasoning.effort、thinking.*、enable_thinking、
// output_config.effort 等写法；只表达开关时按最低档 low 处理，避免上游默认档狂想。
func traeRequestedEffortOf(body map[string]any) *string {
	if body == nil {
		return nil
	}
	// 直接给的字符串档位优先（保留客户端原词，含 xhigh/extra_high 方言）。
	if v, ok := body["reasoning_effort"].(string); ok && strings.TrimSpace(v) != "" {
		return &v
	}
	if v, ok := body["reasoning_effort_level"].(string); ok && strings.TrimSpace(v) != "" {
		return &v
	}
	if v, ok := body["reasoning"].(string); ok && strings.TrimSpace(v) != "" {
		return &v
	}
	// 对象/嵌套写法：交由统一意图层解析。无敏感度要求时按开关处理。
	if it := ParseClientIntent(body); !it.IsZero() {
		if it.Want == ThinkOff {
			// Trae 关不掉思考，关闭意图退到最低档 light（由 traeEffortPick 处理）。
			lvl := "off"
			return &lvl
		}
		if it.Effort != EffortEmpty {
			v := string(it.Effort)
			return &v
		}
		// 只有预算或开关：按最低档处理。
		lvl := "low"
		return &lvl
	}
	// ParseClientIntent 不认的强度写法：reasoning.effort / thinking.effort /
	// thinking.level / output_config.effort（对象或字符串）。
	if v := traeNestedEffort(body); v != "" {
		return &v
	}
	return nil
}

// traeNestedEffort 取嵌套思考强度（reasoning.effort / thinking.effort|level /
// output_config.effort）；raw=false 表示没有可识别的强度。
func traeNestedEffort(body map[string]any) string {
	if r, ok := body["reasoning"].(map[string]any); ok {
		if v, ok := r["effort"].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if th, ok := body["thinking"].(map[string]any); ok {
		for _, k := range []string{"effort", "level"} {
			if v, ok := th[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	for _, k := range []string{"output_config", "outputConfig"} {
		if oc, ok := body[k].(map[string]any); ok {
			if v, ok := oc["effort"].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// traeRequestedEffortResolve 新通道档位解析（function 固定 solo_agent）
func (a *App) traeRequestedEffortResolve(src, body map[string]any, model string) *string {
	return a.traeEffortResolve(src, model, "solo_agent", traeRequestedEffortOf(body))
}

// ---- 请求体加密（协议算法） ----

// traeA3AEAD 按 salt 异或基础密钥前 8 字节派生密钥并构造 AES-256-GCM。
func traeA3AEAD(salt []byte) (cipher.AEAD, error) {
	baseKey, err := hex.DecodeString(traeA3BaseKeyHex)
	if err != nil || len(baseKey) != 32 {
		return nil, errors.New("trae agent-v3 内置密钥无效")
	}
	if len(salt) != 8 {
		return nil, errors.New("trae agent-v3 salt 长度无效")
	}
	derived := make([]byte, 32)
	copy(derived, baseKey)
	for i, b := range salt {
		derived[i] ^= b
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// traeA3Encrypt 加密请求体：返回 base64(nonce||密文+tag) 与 salt(hex)/时间戳。
func traeA3Encrypt(plaintext string) (body, pin, requestedAt string, err error) {
	salt := make([]byte, 8) // 框架要求：salt 与 nonce 各自随机
	nonce := make([]byte, 12)
	if _, err = rand.Read(salt); err != nil {
		return "", "", "", err
	}
	if _, err = rand.Read(nonce); err != nil {
		return "", "", "", err
	}
	aead, err := traeA3AEAD(salt)
	if err != nil {
		return "", "", "", err
	}
	requestedAt = strconv.FormatInt(time.Now().Unix(), 10)
	payload := aead.Seal(nil, nonce, []byte(plaintext), []byte(requestedAt))
	payload = append(nonce, payload...)
	return base64.StdEncoding.EncodeToString(payload), hex.EncodeToString(salt), requestedAt, nil
}

// traeA3Decrypt 解开 traeA3Encrypt 的密文（仅日志排查用，不改动发往上游的字节）。
// 参数不全或校验不过返回 nil。
func traeA3Decrypt(encBody, pin, requestedAt string) []byte {
	salt, err := hex.DecodeString(strings.TrimSpace(pin))
	if err != nil {
		return nil
	}
	aead, err := traeA3AEAD(salt)
	if err != nil {
		return nil
	}
	blob, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encBody))
	if err != nil || len(blob) < 12+16 {
		return nil
	}
	nonce, sealed := blob[:12], blob[12:]
	plain, err := aead.Open(nil, nonce, sealed, []byte(requestedAt))
	if err != nil {
		return nil
	}
	return plain
}

// ---- 设备与身份 ----

// traeA3EncodeComponent 近似 JS encodeURIComponent（空格转 %20）
func traeA3EncodeComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// traeA3DeviceCPU 把 CPU 型号归成 Intel / AMD
func traeA3DeviceCPU(cpu string) string {
	if strings.Contains(strings.ToLower(cpu), "amd") {
		return "AMD"
	}
	return "Intel"
}

// traeA3Query Prompt 包成 agent-v3 的 query 字段内容
func traeA3Query(prompt string) string {
	return `[{"data":{"content":` + jsonString(prompt) + `},"type":"text"}]`
}

// traeA3RawRules system 提示转成 raw_rules 条目
func traeA3RawRules(system string) []any {
	if system == "" {
		return []any{}
	}
	return []any{map[string]any{
		"file_path": "SYSTEM_INSTRUCTIONS.md", "content": system, "rule_type": "always_apply",
	}}
}

// traeA3ExtraConfig 默认 extra_config（关闭并行 agent / 云端记忆等，与官方 SOLO 一致）
func traeA3ExtraConfig() map[string]any {
	return map[string]any{
		"disable_parallel_agent": true, "enable_todo_list": true, "enable_core_memory": false,
		"enable_ask_user_question_tool_user_config": true, "enable_init_command_user_config": false,
		"enable_chat_memory_user_config": false, "enable_cloud_memory_client_config": false,
		"disable_exit_plan_mode_tool": true, "visible_session_ids": nil, "hooks_configured": false,
	}
}

// traeA3BuildTaskBody 组装 create_agent_task 明文请求体；返回工具白名单
func (a *App) traeA3BuildTaskBody(cred, body map[string]any, model string, effort *string) (map[string]any, map[string]bool, error) {
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return nil, nil, errors.New("messages 至少需要一条消息")
	}
	prompt, system, err := traeA3FlattenForTask(msgs)
	if err != nil {
		return nil, nil, err
	}
	uid := strings.TrimSpace(strOf(cred, "userId"))
	deviceID := strings.TrimSpace(a.traeDeviceID(cred))
	if uid == "" {
		return nil, nil, errors.New("Trae 凭据缺少 userId")
	}
	if deviceID == "" {
		return nil, nil, errors.New("Trae 凭据缺少 deviceId")
	}
	appVer := a.traeAppVersionOf(cred)
	seed := traeProfileSeed(cred, uid)
	prof := traeProfileOf(cred, seed)

	query := traeA3Query(prompt)
	varsJSON := jsonString(traeA3Variables(uid, deviceID, model, prompt, system, prof))
	servers, names, allowed, _ := traeA3ToolSpecs(body)

	bodyMap := map[string]any{
		// 身份与入口
		"user_id": uid, "device_id": deviceID, "ide_version": appVer,
		"plugin_channel": "stable_cn", "agent_type": "solo_agent", "function": "solo_agent",
		"agent_version": "v3", "mode_type": 2, "is_solo_mode": true,
		"session_type": "side_chat", "permission_profile_id": "auto_approval",
		"access_type": 0, "is_remote_req": false, "mcp_folder_base_path": "",
		"is_custom_model": false, "provider": "", "config_source": 1,
		"agent_id": nil, "tunnel_id": nil, "queue_id": nil, "missing_history": nil,
		"conversation_id": traeA3ConversationID(msgs, uid),
		"session_id":      randomHex(24),
		// 模型与输入
		"config_name": model, "model_name": model,
		"extra": map[string]any{"auth_token": strOf(cred, "token"), "user_scope": "marscode"},
		"query": query,
		"user_input": map[string]any{
			"id":       randomHex(24),
			"messages": []any{map[string]any{"type": "text", "text_content": prompt}},
			"query":    query,
		},
		// 工具与历史
		// available_tool_list 必须为 null：非 null 值（空数组或 client_* 列表）会被上游
		// 判定 access_rejected [U002]（2026-12-26 实测；工具声明仍由 mcp_tool_list /
		// mcp_tool_name 承载，置 null 后带工具的请求同样 200 并正常走 SSE）。
		"history_id_list": []any{}, "request_seq": 1,
		"available_tool_list": nil, "mcp_tool_list": servers, "mcp_tool_name": names,
		"custom_agent_list": []any{}, "custom_subagent_info": map[string]any{},
		"skill_list": []any{}, "skill_list_changed": false,
		// 渲染上下文与开关
		"render_context":                     map[string]any{"variables": varsJSON, "references": map[string]any{}},
		"extra_config":                       traeA3ExtraConfig(),
		"enable_decouple_model_extra_config": true, "history_message_limit": 600,
		"raw_rules": traeA3RawRules(system),
	}
	if effort != nil && *effort != "" {
		bodyMap["reasoning_effort_level"] = *effort
	}
	// agent-v3 只认 reasoning_effort_level，不认数值思考预算（对照 Trae2api 反代
	// 与 trae2api-hub 均只发档位）：不透传 thinking_token_budget。
	return bodyMap, allowed, nil
}

// jsonString JSON 序列化成字符串值（不转义 HTML 实体）
func jsonString(v any) string {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "null"
	}
	return strings.TrimRight(sb.String(), "\n")
}

// ---- 请求头与入口 ----

// traeA3Trace 生成 request-id 与配套的 w3c trace id
func traeA3Trace() (requestID, trace, traceparent, flowTraceparent string) {
	requestID = KiroUUID4()
	trace = strings.ReplaceAll(requestID, "-", "")
	if len(trace) > 32 {
		trace = trace[:32]
	}
	traceparent = "00-" + trace + "-" + trace[:16] + "-01"
	flowTraceparent = "04-" + trace + "-" + trace[:16] + "-01"
	return
}

// traeA3AuthHeaders 认证与身份类请求头
func (a *App) traeA3AuthHeaders(cred map[string]any, uid string) []HeaderKV {
	token := strOf(cred, "token")
	return []HeaderKV{
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"X-Ide-Token", token},
		{"X-Cloudide-Token", token},
		{"x-uid", uid},
		{"x-app-id", traeAppIDFor(a, cred)},
	}
}

// traeA3DeviceHeaders 设备画像类请求头
func (a *App) traeA3DeviceHeaders(cred map[string]any, seed string, prof map[string]string, appVer, versionCode string) []HeaderKV {
	return []HeaderKV{
		{"x-app-version-code", versionCode},
		{"x-ide-version-code", versionCode},
		{"x-ide-version-type", "stable"},
		{"x-app-version", appVer},
		{"x-ide-version", appVer},
		{"App-Version", appVer},
		{"x-machine-id", traeMachineFor(cred, seed)},
		{"x-device-id", a.traeDeviceID(cred)},
		{"x-device-type", prof["deviceType"]},
		{"x-device-brand", traeA3EncodeComponent(prof["deviceBrand"])},
		{"x-device-cpu", traeA3DeviceCPU(prof["deviceCpu"])},
		{"x-os-version", traeA3EncodeComponent(prof["osVersion"])},
	}
}

// traeA3BuildHeaders 组装 create_agent_task 请求头
func (a *App) traeA3BuildHeaders(src, cred map[string]any, pin, requestedAt string) []HeaderKV {
	uid := strings.TrimSpace(strOf(cred, "userId"))
	if uid == "" {
		uid = strings.TrimSpace(strOf(src, "userId"))
	}
	appVer := a.traeAppVersionOf(cred)
	versionCode := Itoa(traeVersionCodeOf(cred))
	seed := traeProfileSeed(cred, uid)
	prof := traeProfileOf(cred, seed)
	requestID, trace, traceparent, flowTraceparent := traeA3Trace()

	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "text/event-stream"},
		{"User-Agent", "TraeClient/TTNet"},
		{"x-request-id", requestID},
		{"x-trae-request-id", requestID},
		{"x-custom-trace-id", trace},
		{"x-flow-traceparent", flowTraceparent},
		{"Traceparent", traceparent},
		{"x-plugin-channel", "stable_cn"},
		{"Package-Type", "stable_cn"},
		{"request-traffic-type", "prod"},
		{"X-User-Region", "CN"},
		{"X-Harness", "1"},
		{"X-Bridge-Transport", "aha"},
		{"X-Agent-Host-Type", "0"},
		{"X-Lgw-Req-Sdk-Type", "3"},
		{"X-Request-Pin", pin},
		{"X-Requested-At", requestedAt},
		{"X-Requested-At-Ms", strconv.FormatInt(nowMs(), 10)},
	}
	headers = append(headers, a.traeA3AuthHeaders(cred, uid)...)
	headers = append(headers, a.traeA3DeviceHeaders(cred, seed, prof, appVer, versionCode)...)
	return mergeExtraHeaders(headers, strOf(src, "extra_headers"))
}

// traeA3BuildRequest 构造 create_agent_task 请求；不满足条件返回明确错误
func (a *App) traeA3BuildRequest(src, cred, body map[string]any) (*UpstreamRequest, error) {
	if reason := a.traeA3Ineligible(cred, body); reason != "" {
		return nil, errors.New(reason)
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, errors.New("缺少模型名")
	}
	effort := a.traeRequestedEffortResolve(src, body, model)
	bodyMap, allowed, err := a.traeA3BuildTaskBody(cred, body, model, effort)
	if err != nil {
		return nil, err
	}
	plain, err := encodeJSON(bodyMap)
	if err != nil {
		return nil, err
	}
	encBody, pin, requestedAt, err := traeA3Encrypt(string(plain))
	if err != nil {
		return nil, err
	}
	headers := a.traeA3BuildHeaders(src, cred, pin, requestedAt)
	return &UpstreamRequest{
		URL:     traeA3Origin + traeA3Path,
		Headers: headers,
		Payload: []byte(encBody),
		A3:      &TraeA3Meta{Allowed: allowed, Pin: pin, RequestedAt: requestedAt},
	}, nil
}
