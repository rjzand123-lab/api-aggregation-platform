// 反代渠道的模型目录拉取分派：各协议目录来源完全不同，一律打 /models 必然 404。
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
				Reasoning: m.Reasoning, Promos: m.Promos, BusyLevel: m.BusyLevel,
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
		// 只填 NULL 不覆盖：注册表的 context_window_tokens 是账号理论额度，
		// 不等于单次实际能吃多少（实测源 66 手工 1M 被探针盖回 200,000）。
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
		// 真去问上游 /v1/models；上游不提供就明确报错，不回退内置表
		r := a.IFlowProbeModels(src, key)
		return withItems(fromIFlowResult(r), r), true

	case "qwen-code":
		r := a.QwenProbeModels(src, key, keyID)
		return withItems(fromIFlowResult(r), r), true

	case "doubao":
		// 豆包清单是 model_item_key（不是模型名），但结构与其它渠道一样可枚举。
		// 2026-12-14：brief_list 已不再返回模型菜单，改由聊天页 SSR 提取（见 DoubaoFetchCatalog）。
		cred := DoubaoParseCredential(key)
		if cred == nil {
			return ProbeResult{Message: DoubaoCredentialError(key)}, true
		}
		items, url, err := a.DoubaoFetchCatalog(cred)
		if err != nil || len(items) == 0 {
			msg := "豆包上游菜单拉取失败"
			if err != nil {
				msg += "：" + err.Error()
			}
			return ProbeResult{Message: msg, URL: url}, true
		}
		ids := make([]string, 0, len(items))
		pitems := make([]ProbeModelItem, 0, len(items))
		for _, it := range items {
			ids = append(ids, it.ID)
			pitems = append(pitems, ProbeModelItem{
				ID: it.ID, Name: it.Name, Multiplier: it.Multiplier, Note: it.Note,
			})
		}
		return ProbeResult{OK: true, Models: ids, Items: pitems, URL: url}, true

	case "kiro":
		// Kiro 上游（AWS CodeWhisperer）没有可用凭据拉的模型目录接口，
		// 官方 IDE 的模型清单是客户端内置的。这里**不假装能拉**：
		// 明确告知去手填，而不是去打一个注定 404 的 /models。
		return ProbeResult{Message: "Kiro 上游不提供模型目录接口，请在下方手动填写模型 ID"}, true

	case "alipay":
		// 支付宝 MaaS：模型与可用厂商来自公开模型目录（page-list），
		// 不依赖 API Key；拉不到时降级为提示。
		return a.probeAlipayModels(src), true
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
	// 能力字段走通用扫描器：各协议目录结构不同但都是 []map{id:...}，
	// 按语义键识别即可，新增协议无需另写解析。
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
