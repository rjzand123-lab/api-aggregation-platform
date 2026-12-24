// Qoder 模型目录与探测（protocol=qoder）。
// GET /algo/api/v2/model/list?Encode=1（COSY 签名），assistant[] 按插件口径归一：
// key 即模型 id、enable 才可用、context_config 给上下文档位、缺省输出 32768。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// qoderProbeEntry 归一后的模型条目
type qoderProbeEntry struct {
	ID              string
	Name            string
	ContextWindow   int
	MaxOutputTokens int
	IsReasoning     bool
	SupportsImages  bool
	Efforts         []string
	Source          string
	ContextTiers    map[string]int
	DefaultTier     string
}

// qoderModelCatalogEntries 解析 model/list 响应（对象或数组壳都兼容）
func qoderModelCatalogEntries(body []byte) []qoderProbeEntry {
	var raw any
	if json.Unmarshal(body, &raw) != nil || raw == nil {
		return nil
	}
	// 找 assistant 数组（可能在 data/result 壳里）
	var assistant []any
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 4 || v == nil || assistant != nil {
			return
		}
		m, ok := v.(map[string]any)
		if !ok {
			if arr, ok := v.([]any); ok {
				for _, item := range arr {
					walk(item, depth+1)
				}
			}
			return
		}
		if arr, ok := m["assistant"].([]any); ok {
			assistant = arr
			return
		}
		for _, k := range []string{"data", "result", "body"} {
			if inner, ok := m[k]; ok {
				walk(inner, depth+1)
			}
		}
	}
	walk(raw, 0)
	if assistant == nil {
		return nil
	}
	out := make([]qoderProbeEntry, 0, len(assistant))
	seen := map[string]bool{}
	for _, item := range assistant {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if b, ok := m["enable"].(bool); !ok || !b {
			continue
		}
		id := strings.TrimSpace(strOf(m, "key"))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		e := qoderProbeEntry{
			ID:     id,
			Name:   strings.TrimSpace(strOf(m, "display_name")),
			Source: strings.TrimSpace(strOf(m, "source")),
		}
		if e.Name == "" {
			e.Name = id
		}
		if e.Source == "" {
			e.Source = "system"
		}
		e.ContextWindow = firstInt(m, "max_input_tokens")
		e.MaxOutputTokens = firstInt(m, "max_output_tokens")
		if e.MaxOutputTokens <= 0 {
			e.MaxOutputTokens = 32768
		}
		e.SupportsImages = boolOf(m, "is_vl")
		e.IsReasoning = boolOf(m, "is_reasoning")
		if tc, ok := m["thinking_config"].(map[string]any); ok {
			if def := qoderThinkingDefault(tc); def != nil {
				e.IsReasoning = *def
			}
			if en, ok := tc["enabled"].(map[string]any); ok {
				if efforts, ok := en["efforts"].(map[string]any); ok {
					for id := range efforts {
						if qoderValidEffort(id) {
							e.Efforts = append(e.Efforts, id)
						}
					}
				}
			}
		}
		if cc, ok := m["context_config"].(map[string]any); ok {
			tiers := map[string]int{}
			for key, rawTier := range cc {
				t, ok := rawTier.(map[string]any)
				if !ok {
					continue
				}
				if n := firstInt(t, "token_count"); n > 0 {
					tiers[key] = n
					if b, ok := t["is_default"].(bool); ok && b {
						e.DefaultTier = key
					}
				}
			}
			if len(tiers) > 0 {
				e.ContextTiers = tiers
			}
		}
		if e.ContextWindow <= 0 && e.DefaultTier != "" {
			e.ContextWindow = e.ContextTiers[e.DefaultTier]
		}
		if e.ContextWindow <= 0 {
			e.ContextWindow = 180000
		}
		out = append(out, e)
	}
	return out
}

// qoderThinkingDefault thinking_config.enabled/disabled 的 is_default 判定
func qoderThinkingDefault(tc map[string]any) *bool {
	isDefault := func(v any) (bool, bool) {
		m, ok := v.(map[string]any)
		if !ok {
			return false, false
		}
		b, ok := m["is_default"].(bool)
		return b, ok
	}
	en, hasEn := isDefault(tc["enabled"])
	dis, hasDis := isDefault(tc["disabled"])
	if hasEn && en && !(hasDis && dis) {
		t := true
		return &t
	}
	if hasDis && dis && !(hasEn && en) {
		f := false
		return &f
	}
	return nil
}

// QoderProbeModels 拉取 Qoder 模型目录（COSY 签名请求）
func (a *App) QoderProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	url := qoderModelListURL("china")
	if b := strings.TrimSpace(strOf(src, "base_url")); b != "" {
		url = b
	}
	c := a.QoderResolveCredential(key, keyID)
	if c == nil {
		return IFlowProbeResult{URL: url, Error: "Qoder 凭据无法解析：请重新做 PAT 登录或网页授权"}
	}
	if c.UID == "" || c.Token == "" {
		return IFlowProbeResult{URL: url, Error: "Qoder 凭据缺少 uid/token：请重新做 PAT 登录"}
	}
	headers, err := QoderCOSYHeaders(nil, url, qoderCOSYInputOf(c))
	if err != nil {
		return IFlowProbeResult{URL: url, Error: err.Error()}
	}
	headers = append(headers,
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"User-Agent", "qoder/" + QoderVersion},
	)
	res := a.probeHTTP("GET", url, headers, nil, 30*time.Second)
	if res.Err != nil {
		return IFlowProbeResult{URL: url, Error: "连接 Qoder 模型目录失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return IFlowProbeResult{URL: url, Error: "Qoder 模型目录返回 HTTP " + Itoa(res.HTTP)}
	}
	entries := qoderModelCatalogEntries(res.Body)
	if len(entries) == 0 {
		return IFlowProbeResult{URL: url, Error: "Qoder 模型目录为空（可能账号无可用模型）"}
	}
	models := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		m := map[string]any{
			"id":                e.ID,
			"name":              e.Name,
			"context_window":    e.ContextWindow,
			"max_output_tokens": e.MaxOutputTokens,
			"reasoning":         e.IsReasoning,
			"vision":            e.SupportsImages,
		}
		if len(e.Efforts) > 0 {
			m["efforts"] = e.Efforts
		}
		if len(e.ContextTiers) > 0 {
			m["context_tiers"] = e.ContextTiers
		}
		models = append(models, m)
	}
	return IFlowProbeResult{OK: true, Models: models, URL: url, Count: len(models), Source: "upstream"}
}
