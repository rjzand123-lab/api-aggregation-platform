// 源查询与缓存（APCu 5s → Redis 60s → DB）。
//
// 与 PHP 的 common/source-cache.php 对齐。这里是选源的唯一数据入口，
// 所有过滤（权限/模型/限流/冷却）都建立在这份列表之上。
package app

import (
	"encoding/json"
	"math/rand"
	"sort"
	"time"
)

// SourcesEnabled 全部启用源（按 priority, id 升序）
func (a *App) SourcesEnabled() []map[string]any {
	if v, ok := a.l1.get("sources_enabled"); ok {
		if rows, ok := v.([]map[string]any); ok {
			return rows
		}
	}
	if cached, err := a.Redis.Get("sources_enabled"); err == nil && cached != "" {
		var rows []map[string]any
		if json.Unmarshal([]byte(cached), &rows) == nil {
			a.l1.set("sources_enabled", rows, 5*time.Second)
			return rows
		}
	}
	rows, err := a.DB.Query("SELECT * FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC")
	if err != nil {
		return nil
	}
	if b, err := json.Marshal(rows); err == nil {
		a.Redis.SetEX("sources_enabled", 60, string(b))
	}
	a.l1.set("sources_enabled", rows, 5*time.Second)
	return rows
}

// SourceByID 按 id 取单个启用源；不存在返回 nil
//
// 用于探测上游能力等需要单源完整配置的场景。直接复用 SourcesEnabled 的
// 全字段行（SELECT *），不做二次查询，避免与选源路径读到不同数据。
func (a *App) SourceByID(sourceID int) map[string]any {
	for _, s := range a.SourcesEnabled() {
		if intOf(s, "id") == sourceID {
			return s
		}
	}
	return nil
}

// SourcesForUser 当前用户可见源：自有源优先，再全局源；
// 管理员打开「使用用户添加的账号」后，其他用户的自有源也进入调度池。
func (a *App) SourcesForUser(userID *int) []map[string]any {
	all := a.SourcesEnabled()
	useUser := a.UseUserSourcesEnabled()
	if userID == nil {
		out := make([]map[string]any, 0, len(all))
		for _, s := range all {
			if IntPtrOf(s, "user_id") == nil || useUser {
				out = append(out, s)
			}
		}
		return out
	}
	own := make([]map[string]any, 0, 4)
	global := make([]map[string]any, 0, len(all))
	others := make([]map[string]any, 0, 4)
	for _, s := range all {
		suid := IntPtrOf(s, "user_id")
		switch {
		case suid != nil && *suid == *userID:
			own = append(own, s)
		case suid == nil:
			global = append(global, s)
		case useUser:
			others = append(others, s)
		}
	}
	out := append(own, global...)
	if useUser {
		out = append(out, others...)
	}
	return out
}

// OwnSources 某用户**自有**源（api_sources.user_id = 该用户）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) OwnSources(userID *int) []map[string]any {
	if userID == nil || *userID <= 0 {
		return nil
	}
	rows, err := a.DB.Query(
		"SELECT * FROM api_sources WHERE user_id = ? ORDER BY priority ASC, id ASC", *userID)
	if err != nil {
		return nil
	}
	return rows
}

// SourceSupports 源是否支持该模型（models 含 "*" 或明确列出）
//
// 详细决策记录已移入知识库与提交说明。
func SourceSupports(src map[string]any, model string) bool {
	models := jsonStrings(strOf(src, "models"))
	if models == nil || hasWildcard(models) {
		return true
	}
	for _, m := range models {
		if m == model {
			return true
		}
	}
	// 别名命中：本源某个模型对外就叫这个名字
	if _, ok := SourceModelByAlias(src, model); ok {
		return true
	}
	return false
}

// SourceRouteAllowed 当前密钥能否路由到该源
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) SourceRouteAllowed(keyType *int, src map[string]any, userID *int, tierMask *int) bool {
	// 用户自有/赞助绑定的源：不看档位，绑上即用
	suid := IntPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, a.userRelayAllowed(userID))
}

// userRelayAllowed 按用户 ID 判定反代权限（等级达最高 或 持有有效反代额度）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) userRelayAllowed(userID *int) bool {
	if userID == nil || *userID <= 0 {
		return false
	}
	// 2026-12-19：自用模式下付费门槛全开
	if a.SelfUseModeOn() {
		return true
	}
	if u, err := a.UserByID(*userID); err == nil && u != nil {
		if intOf(u, "level") >= LevelMax {
			return true
		}
	}
	return a.UserExtraRelayAllowed(*userID)
}

// SourceRouteAllowedRelay 带「反代权限」的版本
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) SourceRouteAllowedRelay(keyType *int, src map[string]any, userID *int, tierMask *int, relayAllowed bool) bool {
	suid := IntPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, relayAllowed)
}

// ---- 合并自 sources_part2.go ----

// 本文件由 sources.go 按职责拆分而来（原文件超 200 行硬上限）。

// SourceAllowedForRelay 纯档位/反代权限判定，可叠加「额度授予的反代权限」
// 详细决策记录已移入知识库与提交说明。
func (a *App) SourceAllowedForRelay(keyType *int, src map[string]any, tierMask *int, relayAllowed bool) bool {
	tier := intOf(src, "tier")
	// 反代渠道：按最高档位放行（TierEffective 把 4 折算成 3）
	if tier == TierRelay {
		// 超级密钥 / 全权限密钥：天然放行
		if keyType == nil || *keyType == 5 {
			return true
		}
		// 有档位掩码：按「最高档」（bit3）判定
		if tierMask != nil {
			return KeyMaskAllowsTier(*tierMask, TierRelay)
		}
		// 无掩码的旧密钥（只有 key_type）：按 key_type 语义回退。
		// 详细决策记录已移入知识库与提交说明。
		return relayAllowed
	}
	if tierMask != nil {
		return KeyMaskAllowsTier(*tierMask, tier)
	}
	return KeyTypeAllowsTier(keyType, tier)
}

// ---------------------------------------------------------------- 源密钥

// SourceKeysEnabled 某源启用中的上游密钥；附带冷却恢复（连续失败且已过 60s 的重置）
func (a *App) SourceKeysEnabled(sourceID int) []map[string]any {
	procKey := "sk:" + Itoa(sourceID)
	// 最小 App（单测/安装早期）没有 L1 缓存与数据库：直接返回空，
	// 不能因为缓存未初始化就 panic 掉整个请求。
	if a.l1 == nil || a.DB == nil {
		return nil
	}
	if v, ok := a.l1.get(procKey); ok {
		if rows, ok := v.([]map[string]any); ok {
			return rows
		}
	}
	redisKey := "source_keys:" + Itoa(sourceID)
	if cached, err := a.Redis.Get(redisKey); err == nil && cached != "" {
		var keys []map[string]any
		if json.Unmarshal([]byte(cached), &keys) == nil {
			a.recoverCooledKeys(keys, redisKey)
			a.l1.set(procKey, keys, 10*time.Second)
			return keys
		}
	}
	keys, err := a.DB.Query(
		"SELECT * FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC", sourceID)
	if err != nil {
		return nil
	}
	// 阶段 3 §6.6：保证返回行带 account_key（列缺失/为空时按明文派生补齐）。
	a.fillAccountKeys(sourceID, keys)
	a.recoverCooledKeys(keys, "")
	if b, err := json.Marshal(keys); err == nil {
		a.Redis.SetEX(redisKey, 30, string(b))
	}
	a.l1.set(procKey, keys, 10*time.Second)
	return keys
}

// SourceKeysAll 某源下全部上游密钥（含停用），供签到等收益动作使用。
//
// 与 SourceKeysEnabled 的区别：那个只回 enabled=1（转发选源用）；
// 停用账号不再接流量，但每日签到仍应照常执行。
func (a *App) SourceKeysAll(sourceID int) []map[string]any {
	if a.DB == nil {
		return nil
	}
	keys, err := a.DB.Query(
		"SELECT * FROM source_keys WHERE source_id = ? ORDER BY id ASC", sourceID)
	if err != nil {
		return nil
	}
	return keys
}

// recoverCooledKeys 重置「连续失败但已超过 60s 未使用」的密钥，使其重新参与轮换。
// 与 PHP 的 recover_cooled_keys 一致：只清 consecutive_fail，不动其它状态。
func (a *App) recoverCooledKeys(keys []map[string]any, redisKey string) {
	now := time.Now()
	cutoff := now.Add(-60 * time.Second)
	var toReset []int
	for _, k := range keys {
		cf := intOf(k, "consecutive_fail")
		if cf <= 0 {
			continue
		}
		lastUsed := strOf(k, "last_used")
		if lastUsed == "" {
			toReset = append(toReset, intOf(k, "id"))
			continue
		}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", lastUsed, a.locOrUTC()); err == nil {
			if t.Before(cutoff) {
				toReset = append(toReset, intOf(k, "id"))
			}
		}
	}
	if len(toReset) == 0 {
		return
	}
	for _, id := range toReset {
		a.DB.Exec("UPDATE source_keys SET consecutive_fail = 0 WHERE id = ?", id)
	}
	for i := range keys {
		for _, id := range toReset {
			if intOf(keys[i], "id") == id {
				keys[i]["consecutive_fail"] = int64(0)
			}
		}
	}
	if redisKey != "" {
		if b, err := json.Marshal(keys); err == nil {
			a.Redis.SetEX(redisKey, 30, string(b))
		}
	}
}

// SourceMapModel 源级模型映射（客户端模型名 → 上游模型名）
// 详细决策记录已移入知识库与提交说明。
func SourceMapModel(src map[string]any, model string) string {
	mapped := model
	// 真名优先：请求名已经是本源真实模型名时不走别名层，
	// 避免「别名恰好与本源另一模型的真名相同」时请求被劫持到别的模型。
	if !SourceDeclaresRealModel(src, model) {
		if real, ok := SourceModelByAlias(src, model); ok {
			mapped = real
		}
	}
	m := jsonMap(strOf(src, "model_map"))
	if v, ok := m[mapped]; ok {
		return v
	}
	return mapped
}

// SourceVisionModels 源的视觉模型列表（去掉 "*"）
func SourceVisionModels(src map[string]any) []string {
	list := jsonStrings(strOf(src, "vision_models"))
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v != "*" {
			out = append(out, v)
		}
	}
	return out
}

// SourceHasVision 源是否支持视觉
func SourceHasVision(src map[string]any) bool {
	return len(SourceVisionModels(src)) > 0
}

// ---------------------------------------------------------------- 排序

// ---- 合并自 sources_part3.go ----

// 本文件由 sources.go 按职责拆分而来（原文件超 200 行硬上限）。

// SourceCandidatesSort 候选源排序（2026-12-07 重写，需求方口径）
// 详细决策记录已移入知识库与提交说明。
func (a *App) SourceCandidatesSort(cands []map[string]any, model string, extraMask int) []map[string]any {
	// 先打乱：同优先级的相对次序由此决定（见文件头「随机怎么实现」）
	rand.Shuffle(len(cands), func(i, j int) {
		cands[i], cands[j] = cands[j], cands[i]
	})

	// groupOf 返回 (分组, 归一键后的档位)。分组 0 = 额度包解锁，1 = 密钥绑定。
	groupOf := func(src map[string]any) (int, int) {
		tier := TierEffective(intOf(src, "tier"))
		if extraMask != 0 && tier >= 0 && tier <= TierMax && extraMask&(1<<uint(tier)) != 0 {
			return 0, tier
		}
		return 1, tier
	}

	sort.SliceStable(cands, func(i, j int) bool {
		gi, ti := groupOf(cands[i])
		gj, tj := groupOf(cands[j])
		if gi != gj {
			return gi < gj // 额度包组整体在前
		}
		if ti != tj {
			if gi == 0 {
				return ti > tj // 额度包：档位高的先消耗
			}
			return ti < tj // 绑定档：低档先（超级密钥多档时的兜底，保持旧行为）
		}
		return intOf(cands[i], "priority") < intOf(cands[j], "priority")
	})
	return cands
}
