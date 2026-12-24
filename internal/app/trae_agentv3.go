// Trae agent-v3 create_agent_task 通道：开关、请求体加密、身份头与入口。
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

// traeA3BaseKeyHex create_agent_task 请求体加密内置密钥（AES-256-GCM）
const traeA3BaseKeyHex = "6195f24ca4d430f8a4833de7db8dac37d148a084e7464a351ffa68585c16b955"

// TraeA3Meta 响应侧翻译所需的元信息（工具白名单）
type TraeA3Meta struct {
	Allowed map[string]bool
	// Pin / RequestedAt 是请求体加密时的 salt 与 AAD（分别对应
	// X-Request-Pin / X-Requested-At 请求头），供日志落盘时解出明文。
	Pin         string
	RequestedAt string
}

// traeA3SettingOn 新通道开关：设置项 trae_agent_v3=0 时强制回旧通道
func traeA3SettingOn(a *App) bool {
	v := strings.TrimSpace(a.SettingGet("trae_agent_v3", "1"))
	return v != "0" && !strings.EqualFold(v, "off") && !strings.EqualFold(v, "false")
}

// traeA3Eligible 当前凭据与请求是否走新通道（CN 个人版、当前轮无图）
func traeA3Eligible(a *App, src, cred map[string]any, body map[string]any) bool {
	if !traeA3SettingOn(a) || strOf(src, "_trae_legacy") == "1" || intOf(src, "trae_legacy") == 1 {
		return false
	}
	if cred == nil || traeIsIntlCredential(cred) || traeIsEnterpriseGateway(strOf(cred, "gateway")) {
		return false
	}
	if strings.TrimSpace(strOf(cred, "userId")) == "" || strings.TrimSpace(a.traeDeviceID(cred)) == "" {
		return false
	}
	msgs, _ := body["messages"].([]any)
	return len(msgs) > 0 && !traeA3HasCurrentImage(msgs)
}

// traeRequestedEffortOf 客户端显式档位或意图兜底（旧/新通道共用）
func traeRequestedEffortOf(body map[string]any) *string {
	var requested *string
	if v, ok := body["reasoning_effort"].(string); ok && strings.TrimSpace(v) != "" {
		requested = &v
	} else if v, ok := body["reasoning"].(string); ok && strings.TrimSpace(v) != "" {
		requested = &v
	}
	// 统一意图兜底：thinking/enable_thinking 按 low 解析
	if requested == nil {
		if it := ParseClientIntent(body); it.Want == ThinkOn {
			lvl := "low"
			requested = &lvl
		}
	}
	return requested
}

// traeRequestedEffortResolve 新通道档位解析（function 固定 solo_agent）
func (a *App) traeRequestedEffortResolve(src, body map[string]any, model string) *string {
	return a.traeEffortResolve(src, model, "solo_agent", traeRequestedEffortOf(body))
}

// traeA3Encrypt AES-256-GCM 加密请求体，返回 base64 体与 pin / 时间戳
func traeA3Encrypt(plaintext string) (body, pin, requestedAt string, err error) {
	baseKey, derr := hex.DecodeString(traeA3BaseKeyHex)
	if derr != nil || len(baseKey) != 32 {
		return "", "", "", errors.New("trae agent-v3 内置密钥无效")
	}
	salt := make([]byte, 8)
	nonce := make([]byte, 12)
	if _, err = rand.Read(salt); err != nil {
		return "", "", "", err
	}
	if _, err = rand.Read(nonce); err != nil {
		return "", "", "", err
	}
	key := make([]byte, 32)
	copy(key, baseKey)
	for i := 0; i < 8; i++ {
		key[i] ^= salt[i]
	}
	requestedAt = strconv.FormatInt(time.Now().Unix(), 10)
	block, berr := aes.NewCipher(key)
	if berr != nil {
		return "", "", "", berr
	}
	gcm, gerr := cipher.NewGCM(block)
	if gerr != nil {
		return "", "", "", gerr
	}
	sealed := gcm.Seal(nil, nonce, []byte(plaintext), []byte(requestedAt))
	blob := make([]byte, 0, len(nonce)+len(sealed))
	blob = append(blob, nonce...)
	blob = append(blob, sealed...)
	return base64.StdEncoding.EncodeToString(blob), hex.EncodeToString(salt), requestedAt, nil
}

// traeA3Decrypt 解开 traeA3Encrypt 的密文（日志排查用，不改动发往上游的字节）。
//
// pin 即 X-Request-Pin（salt 的 hex），requestedAt 即 X-Requested-At（AAD）。
// 参数不全或校验不过返回 nil，调用方应保留原密文，不丢数据。
func traeA3Decrypt(encBody, pin, requestedAt string) []byte {
	baseKey, derr := hex.DecodeString(traeA3BaseKeyHex)
	if derr != nil || len(baseKey) != 32 {
		return nil
	}
	salt, serr := hex.DecodeString(strings.TrimSpace(pin))
	if serr != nil || len(salt) != 8 {
		return nil
	}
	blob, berr := base64.StdEncoding.DecodeString(strings.TrimSpace(encBody))
	if berr != nil || len(blob) < 12+16 {
		return nil
	}
	key := make([]byte, 32)
	copy(key, baseKey)
	for i := 0; i < 8; i++ {
		key[i] ^= salt[i]
	}
	block, kerr := aes.NewCipher(key)
	if kerr != nil {
		return nil
	}
	gcm, gerr := cipher.NewGCM(block)
	if gerr != nil {
		return nil
	}
	plain, oerr := gcm.Open(nil, blob[:12], blob[12:], []byte(requestedAt))
	if oerr != nil {
		return nil
	}
	return plain
}

// traeA3EncodeComponent 近似 JS encodeURIComponent（空格转 %20）
func traeA3EncodeComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// traeA3DeviceCPU PR 口径：CPU 型号归成 Intel / AMD
func traeA3DeviceCPU(cpu string) string {
	if strings.Contains(strings.ToLower(cpu), "amd") {
		return "AMD"
	}
	return "Intel"
}

// traeA3BuildTaskBody 组装 create_agent_task 明文请求体；返回工具白名单
func (a *App) traeA3BuildTaskBody(cred, body map[string]any, model string, effort *string) (map[string]any, map[string]bool, error) {
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return nil, nil, errors.New("messages must be a non-empty array")
	}
	prompt, system, err := traeA3FlattenForTask(msgs)
	if err != nil {
		return nil, nil, err
	}
	uid := strings.TrimSpace(strOf(cred, "userId"))
	deviceID := strings.TrimSpace(a.traeDeviceID(cred))
	if uid == "" {
		return nil, nil, errors.New("Trae credential has no userId")
	}
	if deviceID == "" {
		return nil, nil, errors.New("Trae identity has no deviceId")
	}
	appVer := a.traeAppVersionOf(cred)
	seed := traeProfileSeed(cred, uid)
	prof := traeProfileOf(cred, seed)

	query := `[{"data":{"content":` + jsonString(prompt) + `},"type":"text"}]`
	vars := traeA3Variables(uid, deviceID, model, prompt, system, prof)
	varsJSON := jsonString(vars)
	servers, names, allowed, available := traeA3ToolSpecs(body)
	rawRules := []any{}
	if system != "" {
		rawRules = append(rawRules, map[string]any{
			"file_path": "SYSTEM_INSTRUCTIONS.md", "content": system, "rule_type": "always_apply",
		})
	}
	bodyMap := map[string]any{
		"agent_id": nil, "tunnel_id": nil, "is_custom_model": false, "provider": "",
		"conversation_id": traeA3ConversationID(msgs, uid),
		"session_id":      randomHex(24),
		"user_id":         uid, "device_id": deviceID, "ide_version": appVer,
		"plugin_channel": "stable_cn", "agent_type": "solo_agent", "function": "solo_agent",
		"config_name": model, "model_name": model, "config_source": 1,
		"agent_version": "v3", "mode_type": 2, "is_solo_mode": true,
		"session_type": "side_chat", "permission_profile_id": "auto_approval",
		"extra": map[string]any{"auth_token": strOf(cred, "token"), "user_scope": "marscode"},
		"query": query,
		"user_input": map[string]any{
			"id":       randomHex(24),
			"messages": []any{map[string]any{"type": "text", "text_content": prompt}},
			"query":    query,
		},
		"history_id_list": []any{}, "missing_history": nil,
		"available_tool_list": available, "mcp_tool_list": servers, "mcp_tool_name": names,
		"render_context": map[string]any{"variables": varsJSON, "references": map[string]any{}},
		"request_seq":    1, "queue_id": nil,
		"custom_agent_list": []any{}, "custom_subagent_info": map[string]any{},
		"extra_config": map[string]any{
			"disable_parallel_agent": true, "enable_todo_list": true, "enable_core_memory": false,
			"enable_ask_user_question_tool_user_config": true, "enable_init_command_user_config": false,
			"enable_chat_memory_user_config": false, "enable_cloud_memory_client_config": false,
			"disable_exit_plan_mode_tool": true, "visible_session_ids": nil, "hooks_configured": false,
		},
		"skill_list": []any{}, "skill_list_changed": false,
		"access_type": 0, "is_remote_req": false, "mcp_folder_base_path": "",
		"enable_decouple_model_extra_config": true, "history_message_limit": 600,
		"raw_rules": rawRules,
	}
	if effort != nil && *effort != "" {
		bodyMap["reasoning_effort_level"] = *effort
	}
	// 思考预算：上游对不认识字段静默忽略，透传纯额度字段不另造开关。
	copyThinkBudget(bodyMap, body)
	return bodyMap, allowed, nil
}

// jsonString JSON 序列化成字符串值（不转义 HTML）
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	s := string(b)
	s = strings.ReplaceAll(s, "\u003c", "<")
	s = strings.ReplaceAll(s, "\u003e", ">")
	s = strings.ReplaceAll(s, "\u0026", "&")
	return s
}

// traeA3BuildHeaders 组装 create_agent_task 请求头
func (a *App) traeA3BuildHeaders(src, cred map[string]any, pin, requestedAt string) []HeaderKV {
	token := strOf(cred, "token")
	uid := strings.TrimSpace(strOf(cred, "userId"))
	if uid == "" {
		uid = strings.TrimSpace(strOf(src, "userId"))
	}
	appVer := a.traeAppVersionOf(cred)
	versionCode := Itoa(traeVersionCodeOf(cred))
	requestID := KiroUUID4()
	trace := strings.ReplaceAll(requestID, "-", "")
	if len(trace) > 32 {
		trace = trace[:32]
	}
	seed := traeProfileSeed(cred, uid)
	prof := traeProfileOf(cred, seed)
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"X-Ide-Token", token},
		{"X-Cloudide-Token", token},
		{"x-uid", uid},
		{"x-request-id", requestID},
		{"x-trae-request-id", requestID},
		{"Accept", "text/event-stream"},
		{"User-Agent", "TraeClient/TTNet"},
		{"x-app-id", traeAppIDFor(a, cred)},
		{"x-app-version-code", versionCode},
		{"x-ide-version-code", versionCode},
		{"x-ide-version-type", "stable"},
		{"x-plugin-channel", "stable_cn"},
		{"Package-Type", "stable_cn"},
		{"request-traffic-type", "prod"},
		{"x-custom-trace-id", trace},
		{"x-flow-traceparent", "04-" + trace + "-" + trace[:16] + "-01"},
		{"x-machine-id", traeMachineFor(cred, seed)},
		{"x-device-id", a.traeDeviceID(cred)},
		{"x-device-type", prof["deviceType"]},
		{"x-device-brand", traeA3EncodeComponent(prof["deviceBrand"])},
		{"x-device-cpu", traeA3DeviceCPU(prof["deviceCpu"])},
		{"x-os-version", traeA3EncodeComponent(prof["osVersion"])},
		{"x-app-version", appVer},
		{"x-ide-version", appVer},
		{"App-Version", appVer},
		{"X-User-Region", "CN"},
		{"X-Harness", "1"},
		{"X-Bridge-Transport", "aha"},
		{"X-Agent-Host-Type", "0"},
		{"X-Lgw-Req-Sdk-Type", "3"},
		{"Traceparent", "00-" + trace + "-" + trace[:16] + "-01"},
		{"X-Request-Pin", pin},
		{"X-Requested-At", requestedAt},
		{"X-Requested-At-Ms", strconv.FormatInt(nowMs(), 10)},
	}
	return mergeExtraHeaders(headers, strOf(src, "extra_headers"))
}

// traeA3BuildRequest 构造 create_agent_task 请求；不满足条件返回 (nil, nil)
func (a *App) traeA3BuildRequest(src, cred, body map[string]any) (*UpstreamRequest, error) {
	if !traeA3Eligible(a, src, cred, body) {
		return nil, nil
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

// traeA3WantsFallback 新通道失败是否值得回退旧 llm_utils_chat：
// 网络错误、400/404/429/5xx 回退；401/402/403 属凭据/额度问题，回退无意义。
func traeA3WantsFallback(res *UpstreamResponse) bool {
	if res == nil || res.Err != nil || res.HTTP == 0 {
		return true
	}
	if res.HTTP == 401 || res.HTTP == 402 || res.HTTP == 403 {
		return false
	}
	return res.HTTP < 200 || res.HTTP >= 300
}
