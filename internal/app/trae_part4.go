// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/sha256"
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
	// 槽位口径：**默认 chat_v3**，不再默认 solo_agent（2026-11-27 实测修正）
	//
	// ## solo_agent 的问题（实测证据）
	//
	// 用真实凭据直连上游对比两个槽位，各测两次：
	//
	//	solo_agent + 带 tool_calls 历史 → HTTP 200 但 event:error
	//	  {"code":4011,"message":"...exceeded the rate limit..."}
	//	chat_v3    + 同一份请求        → HTTP 200 正常返回 token 流，含 tool_calls
	//
	// 4011 是**限流**，不是参数错——说明 solo_agent 走的是 Trae 的 Solo
	// 编程助手配额池，与我们这种「每轮都带大量工具定义 + 长工具历史」的
	// 调用模式不匹配，几乎每次都被限掉。表现就是：模型回了半截话，
	// 或者干脆说「我无法访问你的文件系统」——因为它拿不到工具调用结果。
	//
	// ## 为什么 chat_v3 是对的
	//
	// chat_v3 是普通对话槽位，实测能正常接受 tool_calls 历史并继续调工具，
	// 也不受 Solo 配额限制。它同样不是「纯对话」——上游照样回 tool_calls，
	// agent 能力不丢。
	//
	// ## 历史包袱
	//
	// 这里曾把空值/default 兜底成 solo_agent，是为修「扫码登录写死 default
	// 导致上游报 no function config found」那个事故。当时只验证了「能用」，
	// 没验证「用起来是否被限流」。现在两者都验证过：chat_v3 既能用又不限流。
	//
	// "default" 仍不是合法槽位，必须改写；只是改写目标从 solo_agent 换成 chat_v3。
	// 存量凭据里已写死 solo_agent 的，这里也一并改掉——否则那些账号必须
	// 重新扫码才能恢复，管理员不该为我们的 bug 重新登录一遍。
	if function == "" || function == "default" || function == "solo_agent" {
		function = traeDefaultFunction
	}

	payload := map[string]any{
		// appId 走 traeAppIDFor：设置项优先，其次凭据，最后内置默认值。
		// 不能直接用 cred["appId"]——老凭据里存的是已注销的 "nokmjkon"，
		// 上游会对它回 code 2001（详见 traevault_part2.go 的 traeDefaultAppID）。
		"app_id":           traeAppIDFor(a, cred),
		"app_version_code": appVersion,
		"function":         function,
		"model_name":       model,
		"messages":         traeMessages(msgs),
		"stream":           true, // 上游恒为 SSE，非流式由 stream 层聚合
	}
	// 企业版网关必须带 per-call session_id：个人版网关收到它会回 4001，
	// 企业版网关缺它会回 4001，两者互斥，只能按网关分别处理。
	if traeIsEnterpriseGateway(strOf(cred, "gateway")) {
		payload["session_id"] = "sess_" + randomHex(32)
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
//
// 取值优先级（2026-11-25 改造，与 WorkBuddy 同一套机制）：
//  1. relay_account_state 里的覆盖档（后台「更换设备」按钮随机写入的）
//  2. 按本机盐 + userId 确定性派生（默认，无需任何配置）
//
// 为什么要读覆盖档：Trae 上游把 deviceId 当风控维度，且「一台设备通常只签
// 一个账号」。多个账号从同一台桌面机导出时凭据里的 deviceId 完全相同，
// 上游看到的就是「一台设备反复换号」。派生值能让每个账号互不相同，但一旦
// 某个账号被上游标记，唯一出路就是给它换一组干净的设备号——而改本机盐会
// 连带所有账号一起变（等于全站换设备，风险更大）。所以这里必须支持
// 按账号覆盖。
//
// 覆盖档的写入走 relay_device_reset 路由（见 adminrelayaccount.go），
// 它调用 NewRelayDevicePair 生成 36 位十六进制——对 Trae 要再压成 16 位
// 纯数字，见 traeDigitsFromHex。
func (a *App) relayDeviceTrae(accountKey string) string {
	// ① 账号级覆盖优先
	if ov := a.relayDeviceOverride(accountKey); ov != nil {
		if d := traeDigitsFromHex(ov[0]); d != "" {
			return d
		}
	}
	// ② 默认派生
	hexStr := a.relayDeviceDigest("trae", accountKey)
	return traeDigitsFromHex(hexStr)
}

// traeDigitsFromHex 把任意十六进制串压成 16 位纯数字
//
// 上游只接受纯数字的 x-device-id，而设备号覆盖档存的是 36 位十六进制
// （WorkBuddy 的形状），派生值也是十六进制。这里必须做一次**有损但均匀**的
// 压缩，不能简单筛出数字字符——
//
// 曾经的写法是「抽取其中的数字字符、不足 16 位就自我重复」，实测会碰撞：
//
//	0a1b2c3d4e5f6789aaaa → 0123456789012345
//	0a1b2c3d4e5f6789bbbb → 0123456789012345   ← 只差尾部，数字前缀完全相同
//
// 十六进制串里数字字符只占约 5/8，前 16 个数字字符往往落在前缀内，于是
// 大量不同账号得到同一个设备号——恰恰制造出「一台设备多账号」这个我们要
// 消除的风控特征。改为对整串做 sha256 再取十进制数字，任意位置的差异都会
// 均匀扩散到全部 16 位。
func traeDigitsFromHex(hexStr string) string {
	s := strings.TrimSpace(hexStr)
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	// 把摘要的每个字节映射成 0-9，凑满 16 位
	out := make([]byte, 0, 16)
	for _, b := range sum {
		out = append(out, byte('0'+b%10))
		if len(out) == 16 {
			break
		}
	}
	return string(out)
}
