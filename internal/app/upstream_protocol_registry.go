// 上游请求构建的协议分派注册表：协议名 → 构建处理器，BuildRequest 只查表。
package app

import "fmt"

// upstreamBuildHandler 单协议的上游请求构建处理器；参数与旧 BuildRequest switch 分支一致。
type upstreamBuildHandler func(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error)

var upstreamBuildHandlers = map[string]upstreamBuildHandler{}

// registerUpstreamBuild 注册协议处理器；重复注册直接 panic，避免 init 顺序掩盖冲突。
func registerUpstreamBuild(protocol string, h upstreamBuildHandler) {
	if _, ok := upstreamBuildHandlers[protocol]; ok {
		panic("upstream: 重复注册协议处理器 " + protocol)
	}
	upstreamBuildHandlers[protocol] = h
}

func init() {
	registerUpstreamBuild("openai", buildOpenAI)
	registerUpstreamBuild("anthropic", buildAnthropic)
	registerUpstreamBuild("workbuddy", buildWorkBuddy)
	registerUpstreamBuild("trae", buildTrae)
	registerUpstreamBuild("kiro", buildKiro)
	registerUpstreamBuild("qwen-code", buildQwenCode)
	registerUpstreamBuild("qoder", buildQoder)
	registerUpstreamBuild("iflow", buildIFlow)
	registerUpstreamBuild("doubao", buildDoubao)
	registerUpstreamBuild("alipay", buildAlipay)
	registerUpstreamBuild("gemini-cli", buildGeminiCLI)
}

// buildOpenAI OpenAI 兼容源：归一请求体 + Bearer 鉴权。
func buildOpenAI(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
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
}

// buildAnthropic Anthropic Messages 源：chat 请求体转 Anthropic 形状 + x-api-key 头。
func buildAnthropic(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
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
}

// buildWorkBuddy WorkBuddy：OpenAI 方言 + 官方客户端身份头 + token 生命周期管理。
func buildWorkBuddy(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	cred := a.WorkBuddyResolveCredential(upstreamKey, intOf(src, "_key_id"))
	if cred == nil {
		// 凭据解析失败时按裸 token 兜底（与 PHP 行为一致）
		cred = &WorkBuddyCred{AccessToken: upstreamKey}
	}
	// 旧会话接续：渠道开启且本次请求有归一化会话 ID 时，派生稳定的会话/根请求标识。
	convID, rootID := "", ""
	if a.RelaySessionContinueEnabled(src) {
		convID, rootID = WorkBuddyContinueIDs(intOf(src, "_client_key_id"), strOf(src, "_session_id"))
	}
	headers := a.WorkBuddyHeadersWithSession(cred, upstreamKey, convID, rootID)
	// 传入凭据 domain：国际版网关要求首条消息为 system
	payload := a.WorkBuddyPrepareBody(body, cred.Domain)
	raw, err := encodeJSON(payload)
	if err != nil {
		return nil, err
	}
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil
}

// buildTrae Trae：私有 agent JSON + SSE；凭据为 storage.json 解密后的最小凭据 JSON。
func buildTrae(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	// 走 Resolve 而不是 Parse：过期凭据先自动续期并回写。
	// 直接用 Parse 会让「token 过期」变成永久故障，只能人工重新登录。
	cred := a.TraeResolveCredential(upstreamKey, intOf(src, "_key_id"))
	if cred == nil {
		return nil, fmt.Errorf("Trae 渠道凭据不可用：缺少 token/gateway/appId，请重新上传 storage.json")
	}
	return a.TraeBuildRequest(src, cred, body, stream)
}

// buildKiro Kiro：AWS SSO OIDC（Builder ID）+ 私有 JSON + AWS Event Stream 二进制帧。
func buildKiro(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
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
}

// buildQwenCode Qwen Code：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与官方身份头。
func buildQwenCode(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	cred := a.QwenResolveCredential(upstreamKey, intOf(src, "_key_id"))
	if cred == nil || cred.AccessToken == "" {
		return nil, fmt.Errorf("Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
	}
	return QwenBuildRequest(src, cred, body, stream)
}

// buildQoder Qoder：COSY 签名 + Encode=1 请求体编码（payload 是编码后的裸字节）。
func buildQoder(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	cred := a.QoderResolveCredential(upstreamKey, intOf(src, "_key_id"))
	if cred == nil || cred.UID == "" {
		return nil, fmt.Errorf("Qoder 渠道凭据不可用：缺少 token/uid，请重新做 PAT 登录")
	}
	return a.QoderBuildRequest(src, cred, body)
}

// buildIFlow iFlow：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与 iFlow-Cli 身份头。
func buildIFlow(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	cred := IFlowParseCredential(upstreamKey)
	if cred == nil {
		return nil, fmt.Errorf("iFlow 渠道凭据不可用：请填写有效 API Key")
	}
	return IFlowBuildRequest(src, cred, body, stream)
}

// buildDoubao 豆包：网页会话 cookie + 私有 JSON + 字节跳动三行帧（非标准 SSE）。
func buildDoubao(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	cred := DoubaoParseCredential(upstreamKey)
	if cred == nil {
		return nil, fmt.Errorf("豆包渠道凭据不可用：缺少必需 cookie（sessionid / sessionid_ss / sid_tt / uid_tt）")
	}
	return DoubaoBuildRequest(src, cred, body, stream)
}

// buildAlipay 支付宝 MaaS：OpenAI 兼容 + 模型厂商路由字段（provider）校验。
func buildAlipay(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	cred := AlipayParseCredential(upstreamKey)
	if cred == nil {
		return nil, fmt.Errorf("支付宝渠道凭据不可用：请填写有效 API Key")
	}
	return a.AlipayBuildRequest(src, cred, body, stream)
}

// buildGeminiCLI Gemini CLI：Code Assist 私有 JSON；凭据续期 + 项目号发现在 GeminiPrepareRequest 内。
func buildGeminiCLI(a *App, baseURL, upstreamKey string, src, body map[string]any, stream bool) (*UpstreamRequest, error) {
	return a.GeminiPrepareRequest(src, upstreamKey, body, stream)
}
