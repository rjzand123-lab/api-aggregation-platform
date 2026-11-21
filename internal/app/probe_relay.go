// 反代渠道的模型目录拉取分派。
//
// 为什么需要这个文件：通用 ProbeModels（probe.go）假设上游是标准 OpenAI 方言，
// 把 base_url 结尾的 /chat/completions 换成 /models 去打。但 7 套反代协议各有
// **完全不同的目录来源**：
//
//	workbuddy  /v3/config（产品文档，根本不是 /models）
//	trae       私有 /trae/api/...（带签名）
//	qoder      COSY 签名 + 专有路径
//	gemini-cli Code Assist 私有接口
//	iflow      不联网，用内置静态目录（只校验 Key）
//	kiro       静态目录（凭据过期时不去打上游）
//	qwen-code  标准 /v1/models，但要客户端身份头
//
// 一律走 /models 的后果就是 404 —— 这正是「从API源获取」在反代渠道上报
// 「上游返回 404」的根因。本文件把请求按协议分派给各自的实现，
// 让后台那一个按钮对普通源与反代源都能用。
//
// 关联：internal/app/probe.go（通用 ProbeModels，普通源仍走那里）、
//
//	internal/app/{workbuddy_probe,trae_probe,qoder,geminicli,iflow}.go、
//	internal/httpsrv/adminsources.go（source_fetch_models 路由）
package app

import "strings"

// probeRelayModels 反代源目录拉取
//
// 返回与通用 ProbeResult 同形状，便于路由层统一处理。不是反代协议时返回
// handled=false，由调用方回落到通用 ProbeModels。
func (a *App) probeRelayModels(src map[string]any) (res ProbeResult, handled bool) {
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if !RelayProtocols()[protocol] {
		return ProbeResult{}, false
	}

	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}, true
	}
	keyID := intOf(src, "_key_id")

	switch protocol {
	case "workbuddy":
		items, url, errMsg := a.WorkBuddyProbeModelsRich(key)
		if errMsg != "" {
			return ProbeResult{Message: errMsg, URL: url}, true
		}
		ids := make([]string, 0, len(items))
		caps := make(map[string]ModelCaps, len(items))
		for _, m := range items {
			ids = append(ids, m.ID)
			caps[m.ID] = ModelCaps{Vision: m.Vision}
		}
		return ProbeResult{OK: true, Models: ids, Caps: caps, URL: url}, true

	case "trae":
		r := a.TraeProbeModels(src)
		if !r.OK {
			msg := r.Message
			if msg == "" {
				msg = r.Error
			}
			return ProbeResult{Message: msg, URL: r.URL}, true
		}
		return ProbeResult{OK: true, Models: modelIDsFromMaps(r.Models), URL: r.URL}, true

	case "qoder":
		return fromIFlowResult(a.QoderProbeModels(src, key, keyID)), true

	case "gemini-cli":
		return fromIFlowResult(a.GeminiProbeModels(src, key, keyID)), true

	case "iflow":
		// 不联网：只校验 Key，模型来自内置静态目录
		return fromIFlowResult(IFlowProbeModels(src, key)), true

	case "qwen-code":
		return fromIFlowResult(a.QwenProbeModels(src, key, keyID)), true

	case "kiro":
		// Kiro 上游（AWS CodeWhisperer）没有可用凭据拉的模型目录接口，
		// 官方 IDE 的模型清单是客户端内置的。这里**不假装能拉**：
		// 明确告知去手填，而不是去打一个注定 404 的 /models。
		return ProbeResult{Message: "Kiro 上游不提供模型目录接口，请在下方手动填写模型 ID"}, true
	}

	// 已登记但未在此分派：明确报错，而不是悄悄去打 /models 拿一个莫名的 404
	return ProbeResult{Message: "协议 " + protocol + " 暂不支持从上游获取模型目录，请在下方手动填写模型 ID"}, true
}

// fromIFlowResult 把 IFlowProbeResult 归一成 ProbeResult
//
// qoder / gemini-cli / iflow 的目录函数共用这个返回类型（历史原因：
// 最早只有 iflow 需要"从上游取目录"）。
func fromIFlowResult(r IFlowProbeResult) ProbeResult {
	if !r.OK && r.Error != "" {
		return ProbeResult{Message: r.Error, URL: r.URL}
	}
	out := ProbeResult{OK: true, Models: modelIDsFromMaps(r.Models), URL: r.URL}
	if len(out.Models) == 0 {
		return ProbeResult{Message: "上游未返回任何模型", URL: r.URL}
	}
	return out
}

// modelIDsFromMaps 从 []map{id:...} 里取出 id 列表（各协议目录函数返回的形状）
func modelIDsFromMaps(rows []map[string]any) []string {
	out := make([]string, 0, len(rows))
	for _, m := range rows {
		if id := strings.TrimSpace(strOf(m, "id")); id != "" {
			out = append(out, id)
		}
	}
	return out
}
