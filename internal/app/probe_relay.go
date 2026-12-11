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
		catalog := make([]ProbeModelItem, 0, len(items))
		for _, m := range items {
			ids = append(ids, m.ID)
			caps[m.ID] = ModelCaps{
				Vision: m.Vision, Tools: m.Tools, Reasoning: m.Reasoning,
				ContextLength: m.ContextWindow, MaxOutputLength: m.MaxOutputTokens,
			}
			// 倍率透传：这就是「获取模型列表（含倍率）」要显示的值
			catalog = append(catalog, ProbeModelItem{
				ID: m.ID, Name: m.Name, Multiplier: m.Multiplier, Vision: m.Vision,
			})
			// 自动落库（2026-11-24）：上游 /v3/config 本来就给了窗口与输出上限，
			// 拿到就填进 model_meta，管理员不必手工录。
			// 2026-11-27 起改为覆盖写入（上游声明优先，手动仍可在弹窗里改）。
			if m.ContextWindow > 0 || m.MaxOutputTokens > 0 {
				a.AutoFillModelLength(intOf(src, "id"), m.ID, m.ContextWindow, m.MaxOutputTokens)
			}
			// 工具调用 / 推理 / 视觉三项用声明值补（vision 此前被漏掉）
			a.AutoFillModelFlags(intOf(src, "id"), m.ID, m.Tools, m.Reasoning, m.Vision)
		}
		return ProbeResult{OK: true, Models: ids, Caps: caps, Items: catalog, URL: url}, true

	case "trae":
		// 注意：TraeProbeModels 收的是**凭据 map**（TraeParseCredential 的产物），
		// 不是源 map。此前这里直接传 src，TraeCredentialError 必然报错，
		// 于是「获取模型列表」永远返回 0 个模型（2026-11-24 修复）。
		traeCred := a.TraeResolveCredential(key, keyID)
		if traeCred == nil {
			return ProbeResult{Message: "Trae 凭据无法解析（需要桌面端 state.vscdb 导出的 JSON）"}, true
		}
		r := a.TraeProbeModels(traeCred)
		if !r.OK {
			msg := r.Message
			if msg == "" {
				msg = r.Error
			}
			return ProbeResult{Message: msg, URL: r.URL}, true
		}
		// 自动落库上下文窗口（2026-11-24）：Trae 的倍率注册表带
		// context_window_tokens，拿到就填进 model_meta，不必手工录。
		//
		// **2026-12-09 改为只填 NULL，不再覆盖已有值。**
		//
		// 原注释写着「只填 NULL」，但 AutoFillModelLength 已在 2026-11-27
		// 改成**覆盖写入**（那次是为了让 WorkBuddy 的上游声明能刷新旧值）。
		// 于是这里变成每分钟把注册表的声明值盖回库里：
		//
		//	实测源 66：手工填 1,048,576（实测确认能吃 1M）
		//	→ 约 1 分钟后被探针改回 200,000
		//	→ 请求重新开始被过早裁剪，而界面上看不出是谁改的
		//
		// 注册表里的 context_window_tokens 是**账号理论额度**（dev/max 两档），
		// 不等于单次请求实际能吃多少——实测 1M 就证明声明值偏保守。
		// 实测值必须能压住声明值，否则「测出来的数」永远留不住。
		for _, m := range r.Models {
			mid := strOf(m, "id")
			if cw := intOf(m, "context_window"); mid != "" && cw > 0 {
				a.AutoFillModelLengthIfEmpty(intOf(src, "id"), mid, cw)
			}
		}
		return ProbeResult{OK: true, Models: modelIDsFromMaps(r.Models), Items: itemsFromMaps(r.Models), URL: r.URL}, true

	case "qoder":
		r := a.QoderProbeModels(src, key, keyID)
		return withItems(fromIFlowResult(r), r), true

	case "gemini-cli":
		r := a.GeminiProbeModels(src, key, keyID)
		return withItems(fromIFlowResult(r), r), true

	case "iflow":
		// 不联网：只校验 Key，模型来自内置静态目录
		r := IFlowProbeModels(src, key)
		return withItems(fromIFlowResult(r), r), true

	case "qwen-code":
		r := a.QwenProbeModels(src, key, keyID)
		return withItems(fromIFlowResult(r), r), true

	case "doubao":
		// 豆包模型清单来自网页菜单（brief_list），条目是 model_item_key 而不是
		// 模型名，且「选哪个模型」实际由 mode_id + agent_mode 决定。
		// 这里**不假装能拉**：让管理员按菜单手填 key，比拉一个对不上的列表安全。
		return ProbeResult{Message: "豆包上游的模型清单来自网页菜单（model_item_key），请在下方手动填写模型 key，例如 0 / 3 / 5 / 9 / seed-lite-7b"}, true

	case "kiro":
		// Kiro 上游（AWS CodeWhisperer）没有可用凭据拉的模型目录接口，
		// 官方 IDE 的模型清单是客户端内置的。这里**不假装能拉**：
		// 明确告知去手填，而不是去打一个注定 404 的 /models。
		return ProbeResult{Message: "Kiro 上游不提供模型目录接口，请在下方手动填写模型 ID"}, true
	}

	// 已登记但未在此分派：明确报错，而不是悄悄去打 /models 拿一个莫名的 404
	return ProbeResult{Message: "协议 " + protocol + " 暂不支持从上游获取模型目录，请在下方手动填写模型 ID"}, true
}

// withItems 把 IFlowProbeResult 的 []map 目录提升为结构化 Items
//
// 只在探测成功时补：失败路径的 Items 无意义，前端会直接显示错误文案。
func withItems(out ProbeResult, r IFlowProbeResult) ProbeResult {
	if out.OK && len(r.Models) > 0 {
		out.Items = itemsFromMaps(r.Models)
	}
	return out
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
	// 能力字段统一走通用扫描器（2026-11-24）：
	//
	// qoder / gemini-cli / iflow / qwen-code 的目录结构各不相同，但都
	// 返回 []map{id:...}。这里用 ScanContextWindow / ScanMaxOutput 按语义
	// 识别长度信息，不必为每个协议写一套解析——新增协议只要模型项里
	// 有类似 context_length / max_model_len 的键，就自动生效。
	caps := make(map[string]ModelCaps, len(r.Models))
	for _, m := range r.Models {
		id := strings.TrimSpace(strOf(m, "id"))
		if id == "" {
			continue
		}
		caps[id] = ModelCaps{
			ContextLength:   ScanContextWindow(m),
			MaxOutputLength: ScanMaxOutput(m),
		}
	}
	if len(caps) > 0 {
		out.Caps = caps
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
