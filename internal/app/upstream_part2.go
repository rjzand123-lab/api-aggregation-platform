// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"fmt"
	"strings"
)

// BuildRequest 组装上游请求（仅实现 openai / anthropic 两种标准协议。
// 7 套反代协议各有独立实现，见 upstream_relay.go）
func (a *App) BuildRequest(src map[string]any, upstreamKey string, body map[string]any, stream bool) (*UpstreamRequest, error) {
	// 剔除网关内部私有键，防止随 payload 泄漏到上游。
	//
	// 两个键走这条路：trimCtxKey（"接受降智"判定结果，供 Trae 构造层读）
	// 与 thinkPolicyKey（思考兼容策略，供 400 修复链读）。各协议分支普遍用
	// copyMap(body) 或直接引用 body 构造 payload，不在这里删就会原样
	// 发给上游，轻则被忽略、重则触发上游严格校验报 400。
	StripTrimCtx(body)
	StripThinkPolicy(body)
	baseURL := strings.TrimRight(strOf(src, "base_url"), "/")
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if protocol == "" {
		protocol = "openai"
	}

	switch protocol {
	case "openai":
		payload := a.UpstreamNormalizeOpenAIBody(body)
		if stream {
			payload["stream"] = true
		}
		// 出口统一剔除顶层 null：见 StripNullFields 说明（AMD 的 Zod 校验
		// 会因 "tools":null 直接 400，而这类空字段分散在各个客户端/SDK）
		payload = StripNullFields(payload)
		raw, err := encodeJSON(payload)
		if err != nil {
			return nil, err
		}
		headers := []HeaderKV{
			{"Content-Type", "application/json"},
			{"Authorization", "Bearer " + upstreamKey},
		}
		headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
		return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil

	case "anthropic":
		anth := ChatRequestToAnthropic(body)
		if stream {
			anth["stream"] = true
		}
		anth = StripNullFields(anth)
		raw, err := encodeJSON(anth)
		if err != nil {
			return nil, err
		}
		headers := AnthropicUpstreamHeaders(upstreamKey)
		headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
		return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil

	case "workbuddy":
		// WorkBuddy：OpenAI 方言 + 官方客户端身份头 + token 生命周期管理。
		cred := a.WorkBuddyResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil {
			// 凭据解析失败时按裸 token 兜底（与 PHP 行为一致）
			cred = &WorkBuddyCred{AccessToken: upstreamKey}
		}
		headers := a.WorkBuddyHeaders(cred, upstreamKey)
		// 传入凭据 domain：国际版网关要求首条消息为 system
		payload := a.WorkBuddyPrepareBody(body, cred.Domain)
		raw, err := encodeJSON(payload)
		if err != nil {
			return nil, err
		}
		headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
		return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil

	case "trae":
		// Trae：私有 agent JSON + SSE；凭据为 storage.json 解密后的最小凭据 JSON。
		//
		// 走 Resolve 而不是 Parse：过期凭据先自动续期并回写（2026-12-11）。
		// 直接用 Parse 会让「token 过期」变成永久故障，只能人工重新登录。
		cred := a.TraeResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil {
			return nil, fmt.Errorf("Trae 渠道凭据不可用：缺少 token/gateway/appId，请重新上传 storage.json")
		}
		return a.TraeBuildRequest(src, cred, body, stream)

	case "kiro":
		// Kiro：AWS SSO OIDC（Builder ID）+ 私有 JSON + AWS Event Stream 二进制帧。
		cred := KiroParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("Kiro 渠道凭据不可用：请重新做设备码登录")
		}
		// 凭据过期且有 refreshToken 时先续期（与 PHP kiro_resolve_credential 一致）
		if KiroNeedsRefresh(cred) && cred.RefreshToken != "" {
			if fresh := a.KiroRefreshToken(cred, intOf(src, "_key_id")); fresh != nil {
				cred = fresh
			}
		}
		return a.KiroBuildRequest(src, cred, body, stream)

	case "qoder":
		// Qoder：COSY 签名 + Encode=1 请求体编码（payload 是编码后的裸字节，不能再走 json_encode）。
		cred := a.QoderResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil || cred.UID == "" {
			return nil, fmt.Errorf("Qoder 渠道凭据不可用：缺少 token/uid，请重新做 PAT 登录")
		}
		return QoderBuildRequest(src, cred, body)

	case "qwen-code":
		// Qwen Code：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与官方身份头。
		cred := a.QwenResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil || cred.AccessToken == "" {
			return nil, fmt.Errorf("Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
		}
		return QwenBuildRequest(src, cred, body, stream)

	case "iflow":
		// iFlow：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与 iFlow-Cli 身份头。
		cred := IFlowParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("iFlow 渠道凭据不可用：请填写有效 API Key")
		}
		return IFlowBuildRequest(src, cred, body, stream)

	case "doubao":
		// 豆包：网页会话 cookie + 私有 JSON + 字节跳动三行帧（非标准 SSE）。
		cred := DoubaoParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("豆包渠道凭据不可用：缺少必需 cookie（sessionid / sessionid_ss / sid_tt / uid_tt）")
		}
		return DoubaoBuildRequest(src, cred, body, stream)

	case "gemini-cli":
		// Gemini CLI：Code Assist 私有 JSON；凭据续期 + 项目号发现在 GeminiPrepareRequest 内。
		return a.GeminiPrepareRequest(src, upstreamKey, body, stream)

	default:
		return nil, fmt.Errorf("upstream: protocol %q 暂未在 Go 侧实现（该渠道仍需使用 PHP 版本）", protocol)
	}
}

// UpstreamNormalizeOpenAIBody 通用 OpenAI 兼容源请求体归一
//
// 只做轻量清洗：去掉 assistant 的 reasoning_content、把 assistant 的 null content 改空串。
// 不预先把 developer 改写为 system——支持 developer 的上游能正确接收，不支持的由 400 兜底重试处理。
func (a *App) UpstreamNormalizeOpenAIBody(body map[string]any) map[string]any {
	out := copyMap(body)
	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	cleaned := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			cleaned = append(cleaned, m)
			continue
		}
		if _, has := mm["reasoning_content"]; has {
			a.qualityStrippedCount++
			delete(mm, "reasoning_content")
		}
		if role, _ := mm["role"].(string); role == "assistant" {
			if c, ok := mm["content"]; !ok || c == nil {
				mm["content"] = ""
			}
		}
		cleaned = append(cleaned, mm)
	}
	out["messages"] = cleaned
	return out
}

// mergeExtraHeaders 合并源自定义请求头
//
// 两层过滤，缺一层都是漏洞：
//   - CR/LF（请求头注入）；
//   - 键名黑名单（审查 06 🟡6）：Authorization / Cookie / X-Api-Key / Host /
//     Content-Length 这类由网关按凭据生成的键，允许源配置覆盖就等于把身份
//     交给源配置。保存时已由 ValidateExtraHeaders 拦住（见 extra_headers.go），
//     这里兜的是「改动前就已存进库」的脏配置 —— 跳过该条头并留一次告警，
//     而不是让整请求失败。
func mergeExtraHeaders(headers []HeaderKV, extraJSON string) []HeaderKV {
	extra := jsonMap(extraJSON)
	for k, v := range extra {
		if k == "" {
			continue
		}
		if why := extraHeaderRejectReason(k, v); why != "" {
			warnForbiddenExtraHeader(k, why)
			continue
		}
		headers = append(headers, HeaderKV{k, v})
	}
	return headers
}
