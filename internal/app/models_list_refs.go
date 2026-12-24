// /v1/models 列表装配（阶段 1）：遍历可达源，展开「源 × 公共模型」引用。
package app

import "strings"

// modelsCollectRefs 收集所有可达源下的公共模型引用（不再做跨源能力并集）
func (a *App) modelsCollectRefs(keyType *int, userID *int, tierMask *int) ([]srcModelRef, map[string][]srcModelRef) {
	refs := make([]srcModelRef, 0, 16)
	byPubID := map[string][]srcModelRef{}
	mode := a.ModelBindingsSource()

	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		tier := intOf(src, "tier")
		sid := intOf(src, "id")
		var bindings []ModelBinding
		if mode != "legacy" {
			bindings = a.ChannelModelBindings(sid)
		}
		for _, pub := range modelsSourcePublicNames(mode, src, bindings) {
			id := a.ResolveModelIdentityFor(src, pub)
			model := id.SourceModelID
			if model == "" {
				model = pub
			}
			ref := srcModelRef{
				srcID:   sid,
				model:   model,
				pubName: pub,
				pubID:   a.ModelIDForTier(tier, pub),
				tier:    tier,
				src:     src,
				id:      id,
			}
			refs = append(refs, ref)
			byPubID[ref.pubID] = append(byPubID[ref.pubID], ref)
		}
	}
	return refs, byPubID
}

// modelsSourcePublicNames 纯函数：按绑定来源三态列出该源对外公共模型名（小写去重）。
//
//	legacy 仅 src.models（别名替换为对外名）；new 仅绑定表 public_model；both 为并集。
func modelsSourcePublicNames(mode string, src map[string]any, bindings []ModelBinding) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	add := func(name string, allowSlash bool) {
		name = strings.TrimSpace(name)
		if name == "" || name == "*" {
			return
		}
		if !allowSlash && strings.Contains(name, "/") {
			return
		}
		k := strings.ToLower(name)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, name)
	}
	if mode != "new" {
		for _, m := range jsonStrings(strOf(src, "models")) {
			if m == "*" || strings.TrimSpace(m) == "" {
				continue
			}
			pub := m
			if alias := SourceModelAliasOf(src, m); alias != "" {
				pub = alias
			}
			add(pub, true)
		}
	}
	if mode != "legacy" {
		for _, b := range bindings {
			if b.Status == 0 {
				continue
			}
			add(b.PublicModel, false)
		}
	}
	return out
}
