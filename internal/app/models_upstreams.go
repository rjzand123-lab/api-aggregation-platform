// /v1/models 上游明细装配：渠道×上游模型的 EffectiveCapability、供应商标签与顶层一致能力。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// buildModelUpstream 纯装配函数：由源行、身份与能力（注入）生成单条 upstream 明细。
func buildModelUpstream(src map[string]any, id ModelIdentity, cap *ModelCapability, capOK bool, provider string) ModelUpstream {
	sid := intOf(src, "id")
	ch := strings.TrimSpace(strOf(src, "name"))
	if ch == "" {
		ch = Itoa(sid)
	}
	u := ModelUpstream{
		Provider:      provider,
		Channel:       ch,
		ChannelID:     sid,
		UpstreamModel: id.UpstreamModelNameOf(),
	}
	if capOK && cap != nil {
		if m := cap.ToMap(); len(m) > 0 {
			u.Capabilities = m
		}
	}
	return u
}

// modelsBuildUpstreams 为同一公共模型的全部源引用构建 upstream 明细（保留首次出现顺序）。
func (a *App) modelsBuildUpstreams(refs []srcModelRef) []ModelUpstream {
	out := make([]ModelUpstream, 0, len(refs))
	for _, r := range refs {
		var cap *ModelCapability
		capOK := false
		if r.srcID > 0 {
			cap, capOK = a.EffectiveCapability(r.srcID, r.id.CapabilityModelID)
		}
		provider := ""
		if r.id.ProviderID > 0 {
			provider = a.providerLabel(r.id.ProviderID)
		}
		out = append(out, buildModelUpstream(r.src, r.id, cap, capOK, provider))
	}
	return out
}

// providerLabel 供应商展示名（名称优先、其次 code；表缺失/失败返回空串并短缓存）。
func (a *App) providerLabel(id int) string {
	if a == nil || id <= 0 {
		return ""
	}
	key := "mc:prov:" + Itoa(id)
	if a.l1 != nil {
		if v, ok := a.l1.get(key); ok {
			s, _ := v.(string)
			return s
		}
	}
	label := ""
	if a.DB != nil {
		row, err := a.DB.QueryRow("SELECT code, name FROM providers WHERE id = ? LIMIT 1", id)
		if err == nil {
			label = strings.TrimSpace(strOf(row, "name"))
			if label == "" {
				label = strings.TrimSpace(strOf(row, "code"))
			}
		}
	}
	if a.l1 != nil {
		a.l1.set(key, label, 5*time.Second)
	}
	return label
}

// modelTopCapabilities 兼容字段：仅当全部 upstream 能力一致且非空时输出同一份能力。
func modelTopCapabilities(ups []ModelUpstream) map[string]any {
	if len(ups) == 0 || len(ups[0].Capabilities) == 0 {
		return nil
	}
	firstKey := capabilityMapCanonical(ups[0].Capabilities)
	if firstKey == "" {
		return nil
	}
	for _, u := range ups[1:] {
		if len(u.Capabilities) == 0 || capabilityMapCanonical(u.Capabilities) != firstKey {
			return nil
		}
	}
	out := make(map[string]any, len(ups[0].Capabilities))
	for k, v := range ups[0].Capabilities {
		out[k] = v
	}
	return out
}

// capabilityMapCanonical 稳定 JSON（encoding/json 对 map 键排序）用于能力一致性比较。
func capabilityMapCanonical(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
