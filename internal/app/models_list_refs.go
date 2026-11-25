// /v1/models 列表装配（阶段 1）：遍历可达源，展开「源 × 模型」引用记录。
//
// 从 models_part2.go 的 ModelsList 抽出（原函数 205 行，超 50 行硬上限）。
// 与 PHP _models_aggregate_caps 的行为严格一致：能力并集遍历的是
// **能力缓存里的每个模型**，而不是源配置的模型列表。
package app

// modelsCollectRefs 收集所有可达源下的模型引用，同时汇总能力并集
//
// 返回：
//   - refs        按出现顺序的「源 × 模型」引用
//   - byPubID     对外 ID → 该 ID 下的全部引用（跨源容灾/别名合并）
//   - capsByPubID 对外 ID → 能力并集（reasoning/tools/json_mode/vision）
//   - hasCapsEntry 该对外 ID 在上游能力清单里是否有条目
func (a *App) modelsCollectRefs(keyType *int, userID *int, tierMask *int) (
	refs []srcModelRef,
	byPubID map[string][]srcModelRef,
	capsByPubID map[string]map[string]bool,
	hasCapsEntry map[string]bool,
) {
	byPubID = map[string][]srcModelRef{}
	capsByPubID = map[string]map[string]bool{}
	hasCapsEntry = map[string]bool{}

	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		tier := intOf(src, "tier")
		sid := intOf(src, "id")
		a.aggregateSourceCaps(sid, tier, capsByPubID, hasCapsEntry)
		for _, m := range jsonStrings(strOf(src, "models")) {
			if m == "*" {
				continue
			}
			// 模块 F：配了别名的模型，对外 ID 用别名。
			// 于是「日日新 deepseek-flash」与「魔塔 DeepSeek-V4.1-Flash-1017（别名 deepseek-flash）」
			// 在列表里合并成同一个 ID，客户端只看到一条，请求时自动跨上游容灾。
			pubName := m
			if alias := SourceModelAliasOf(src, m); alias != "" {
				pubName = alias
			}
			pubID := a.ModelIDForTier(tier, pubName)
			ref := srcModelRef{srcID: sid, model: m, pubID: pubID, tier: tier}
			refs = append(refs, ref)
			byPubID[pubID] = append(byPubID[pubID], ref)
		}
	}
	return refs, byPubID, capsByPubID, hasCapsEntry
}

// aggregateSourceCaps 把一个源的能力缓存并入对外 ID 的能力并集
//
// PHP 的 _models_aggregate_caps 是遍历「能力缓存里的每个模型」而不是「源配置的模型列表」：
// 上游 /models 返回的模型集合可能比配置更全（配置只是可调用的子集），
// 能力并集因此可能包含配置里没有的模型。这里严格照搬，避免能力信息丢失。
func (a *App) aggregateSourceCaps(sid, tier int, capsByPubID map[string]map[string]bool, hasCapsEntry map[string]bool) {
	for cm, c := range a.SourceCaps(sid) {
		pubID := a.ModelIDForTier(tier, cm)
		hasCapsEntry[pubID] = true
		if capsByPubID[pubID] == nil {
			capsByPubID[pubID] = map[string]bool{}
		}
		if c.Reasoning {
			capsByPubID[pubID]["reasoning"] = true
		}
		if c.Tools {
			capsByPubID[pubID]["tools"] = true
		}
		if c.JSONMode {
			capsByPubID[pubID]["json_mode"] = true
		}
		if c.Vision {
			capsByPubID[pubID]["vision"] = true
		}
	}
}
