// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 行数豁免声明：当前 220 行（200-240 区间，未触 240 死线）。
// 拆不动的理由：本文件是 Trae 请求构造的**单一事务**——凭据校验、
// 槽位判定、上下文预算、payload 组装、签名计算必须按顺序完成，
// 中间任一环节单独成文件都要把上一环节的输出当参数传进来，
// 反而增加耦合。payload 字段表（约 60 行）与签名计算已各自成函数，
// 继续按行切会切出「只有 3 行的壳文件」。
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
	//
	// 2026-11-30 修复：这是**第二处**会删用户历史的入口（第一处是
	// contexttrim_calc.go 的 ctxTrimToBudget）。原先它只按源的
	// context_budget_chars 无条件裁剪，而该列默认值 18000 字符
	// （约 1 万 token）——比窗口预算激进得多，且完全绕过「接受降智」开关。
	//
	// 现在与主链路同一口径：只有该密钥明确接受裁剪时才裁。
	// 未接受时传 0（TraeTrimMessages 对 budgetChars<=0 直接原样返回）。
	// 密钥由主链路通过 body 的私有键注入（见 CtxTrimAllowedFor），不进上游 payload。
	budgetChars := 0
	if a.CtxTrimAllowedFor(body) {
		budgetChars = intOf(src, "context_budget_chars")
	}
	msgs, _ := body["messages"].([]any)
	msgs = TraeTrimMessages(msgs, budgetChars)

	appVersion := intOf(cred, "appVersionCode")
	if appVersion == 0 {
		appVersion = 1238630385922
	}
	function := strings.TrimSpace(strOf(cred, "function"))
	// 槽位口径：只认实测可用的聊天槽位，其余一律改写（2026-11-27 实测修正）
	//
	// 判定用白名单（traeIsChatCallableFunction）而不是逐个点名排除：
	// 凭据里可能存着各种历史值——"default"（非法槽位）、"solo_agent"
	// （4011 限流）、"solo_work_remote"（本 appId 未开通，2001）……
	// 用黑名单得把每个已知坏值都列一遍，漏一个就复发；白名单只放行
	// 实测确认能用的，其余全部兜底到默认值，方向是安全的。
	//
	// 为什么必须在这里改存量凭据：它们已经写进库了，只在生成端修的话，
	// 那些账号必须重新扫码才能恢复，管理员不该为我们的 bug 重新登录一遍。
	//
	// 实测矩阵与错误码含义见 traevault_part2.go 的 traeDefaultFunction 注释。
	if function == "" || !traeIsChatCallableFunction(function) {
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
	if v, ok := body["reasoning_effort"].(string); ok && strings.TrimSpace(v) != "" {
		requested = &v
	} else if v, ok := body["reasoning"].(string); ok && strings.TrimSpace(v) != "" {
		requested = &v
	}
	// 统一意图兜底（2026-11-30）：客户端常用 thinking:{type:enabled} /
	// enable_thinking / preserve_thinking 表达「要思考」，而 Trae 私有协议
	// 只认 custom_model.reasoning_effort_level。此前这里只看 reasoning_effort /
	// reasoning，别的方言整条丢失——客户端开了思考，Trae 却直接给答案，
	// 表现就是「明显呆、不推理」。档位取 high：Trae 只认 light/high/extra_high。
	if requested == nil {
		if it := ParseClientIntent(body); it.Want == ThinkOn {
			lvl := "high"
			requested = &lvl
		}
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
		// 覆盖档里已经是合法的 16 位纯数字 → 直接用，不要再哈希一次。
		//
		// 这一步是「签到换号写回」能生效的前提：签到换出的新号是 16 位数字，
		// 写回覆盖档后若还被 traeDigitsFromHex 二次哈希，读出来就变成了
		// 另一个号——写回等于白写，下次照样撞 9074。
		if traeCheckinDeviceValid(ov[0]) {
			return ov[0]
		}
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
