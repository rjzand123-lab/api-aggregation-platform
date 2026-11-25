// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"fmt"
	"strings"
)

// TraeBuildRequest 构造 Trae 请求
func (a *App) TraeBuildRequest(src map[string]any, cred map[string]any, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if msg := TraeCredentialError(cred); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}

	// 上下文预算：超出上游窗口会把整条请求打成 4026「上下文超限」
	msgs, _ := body["messages"].([]any)
	msgs = TraeTrimMessages(msgs, intOf(src, "context_budget_chars"))

	appVersion := intOf(cred, "appVersionCode")
	if appVersion == 0 {
		appVersion = 1238630385922
	}
	function := strings.TrimSpace(strOf(cred, "function"))
	if function == "" {
		function = "solo_agent"
	}

	payload := map[string]any{
		"app_id":           strOf(cred, "appId"),
		"app_version_code": appVersion,
		"function":         function,
		"model_name":       model,
		"messages":         traeMessages(msgs),
		"stream":           true, // 上游恒为 SSE，非流式由 stream 层聚合
	}
	if mt := intOf(body, "max_tokens"); mt > 0 {
		payload["max_tokens"] = mt
	}

	// tools：parameters 必须是 JSON 字符串
	if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
		out := make([]any, 0, len(tools))
		for _, t := range tools {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			fn, ok := tm["function"].(map[string]any)
			if ok {
				if _, has := fn["parameters"]; has {
					fn["parameters"] = traeToolParameters(fn["parameters"])
				}
				tm["function"] = fn
			}
			out = append(out, tm)
		}
		payload["tools"] = out
		if tc, ok := body["tool_choice"].(string); ok && tc != "" {
			payload["tool_choice"] = tc
		}
	}

	// 思考档位：挂在 custom_model 里，config_source 必须是数字 1
	var requested *string
	if v, ok := body["reasoning_effort"].(string); ok {
		requested = &v
	} else if v, ok := body["reasoning"].(string); ok {
		requested = &v
	}
	effort := a.traeEffortResolve(src, model, strOf(cred, "function"), requested)
	if effort != nil {
		payload["custom_model"] = map[string]any{
			"provider":                    "",
			"is_preset":                   true,
			"config_name":                 model,
			"config_source":               1, // 必须是数字 1（字符串会被静默降级）
			"model_name":                  model,
			"display_model_name":          model,
			"use_remote_service":          true,
			"multimodal":                  false,
			"reasoning_effort_level":      *effort,
			"prompt_max_tokens":           nil,
			"toolcall_history_max_tokens": nil,
			"extra_config":                nil,
			"persist_meta":                nil,
		}
	}

	raw, err := encodeJSON(payload)
	if err != nil {
		return nil, err
	}
	endpoint, err := TraeChatEndpoint(cred)
	if err != nil {
		return nil, err
	}
	token := strOf(cred, "token")
	// User-Agent 必须显式设置：Go 的默认 UA "Go-http-client/1.1" 会被 Trae 上游
	// 识别为非官方客户端并返回 event:error(code 4011)，而 PHP cURL 默认不发 UA
	// 所以一直正常。用空 UA 与官方 UA 都实测可用，这里取空值以最贴近 cURL 行为。
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"x-ide-token", token},
		{"Accept", "text/event-stream"},
		{"User-Agent", ""},
	}
	// 设备号：按 userId 派生，覆盖凭据原值
	if dev := a.traeDeviceID(cred); dev != "" {
		headers = append(headers, HeaderKV{"x-device-id", dev})
	}
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: endpoint, Headers: headers, Payload: raw}, nil
}

// relayDeviceTrae Trae 设备号：16 位纯数字
func (a *App) relayDeviceTrae(accountKey string) string {
	hexStr := a.relayDeviceDigest("trae", accountKey)
	if hexStr == "" {
		return ""
	}
	digits := make([]byte, 0, len(hexStr))
	for i := 0; i < len(hexStr); i++ {
		c := hexStr[i]
		if c >= '0' && c <= '9' {
			digits = append(digits, c)
		}
	}
	if len(digits) == 0 {
		return ""
	}
	for len(digits) < 16 {
		digits = append(digits, digits...)
	}
	return string(digits[:16])
}
