// Trae 请求构造：凭据校验 → 槽位判定 → 上下文预算 → payload 组装 → 请求头。
//
// 本文件由 trae.go 按职责拆分而来；设备号（x-device-id）派生原先也在这里，
// 已按职责拆到 relaydevice_trae.go——它被主链路、签到换号、后台换设备三处复用，
// 与「构造一条 Trae 请求」不是同一件事。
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
		// 选模型靠**顶层 config_name**，不是 model_name（2026-12-11 实测纠正）
		//
		// 这是本项目最严重的一个协议错误：此前只发 model_name，上游把它当
		// 「内部模型变体名」，在没有顶层 config_name 时**不参与路由**，于是
		// 所有模型都落到该 function 的默认管线——
		//
		//	实测（账号 823，2026-12-11）：
		//	  只发 model_name=DeepSeek-V4-Flash → provider=ep-20261202171509-c84zk（默认）
		//	  改发 config_name=DeepSeek-V4-Flash → provider=ali-deepseek-v4-flash ✅
		//	  改发 config_name=glm-5             → provider=glm-5 ✅
		//	  两个字段同时发                     → 4023 model is unknown ❌
		//
		// 也就是说：用户以为在用 DeepSeek Flash，实际一直在用该槽位的兜底
		// 模型。表现就是「选了模型但回答风格没变」。
		//
		// config_name 必须**逐字等于**该 function 目录里的 config_info_list[].config_name
		// （大小写敏感）。model 是映射后的上游名，值与之相同，一并发送以与
		// 官方客户端一致；但**绝不能同时发顶层 model_name**（会 4023）。
		"model":            model,
		"config_name":      model,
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
	// 传**归一化后**的 function，不是凭据原值（2026-12-11 修正）：
	// 上面已把空值/非法槽位改写成 traeDefaultFunction，而档位声明是按
	// by_function 分组的。拿凭据原值去查，会漏掉归一化后那个槽位的声明，
	// 于是明明声明了 high/extra_high，却被当成「无声明」走静态映射。
	effort := a.traeEffortResolve(src, model, function, requested)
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
