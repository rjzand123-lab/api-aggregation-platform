// abilities 物化索引：模型×渠道 可用性索引（路由加速用）
//
// 对应 PHP common/abilities.php。
//
// 为什么需要它：选源原本是「遍历所有源、逐个判 source_supports」，源多时
// 每次请求都要扫全表。abilities 表把「哪个模型在哪个渠道可用」物化成
// (model_name, channel_id) 行，开启 route_use_abilities 后先用索引把候选
// 缩小，再走原有的档位/限流/冷却过滤。
//
// 关键设计（都是 PHP 里踩过的坑）：
//   - 索引未命中时**必须回退线性扫描**：索引可能没重建、或该源是 '*' 透传源。
//     否则「索引一空就 503」，明明有可用源却报没源。
//   - 用户自有源不参与索引过滤：用户端路由直接改写自有源，没有重建钩子，
//     用索引会漏掉它们。
//   - 开关默认 0（线性扫描），行为与未引入本模块时完全一致。
//   - 重建成功后必须清缓存，否则路由读到旧候选。
package app

import (
	"encoding/json"
)

// AbilitiesTTLRedis abilities 缓存 TTL（秒）
const AbilitiesTTLRedis = 60

// abilitiesCacheKey 缓存键（与 PHP 共用同一前缀，两边可互读）
func abilitiesCacheKey(model string) string { return "abilities:" + model }

// AbilitiesLookup 某模型的候选渠道行
//
// 返回按 priority、channel_id 升序；无则空数组。
// 缓存顺序：Redis → DB。DB 结果回写 Redis。
func (a *App) AbilitiesLookup(model string) []map[string]any {
	if model == "" {
		return nil
	}
	ck := abilitiesCacheKey(model)

	if a.Redis != nil {
		if raw, err := a.Redis.Get(ck); err == nil && raw != "" {
			var rows []map[string]any
			if json.Unmarshal([]byte(raw), &rows) == nil {
				return rows
			}
		}
	}

	if a.DB == nil {
		return nil
	}
	// 2026-11-30 清理死字段 weight：
	// 它此前被 SELECT 出来、放进 map、还进了 Redis 缓存，但**没有任何
	// 排序或选择逻辑读它**（SelectorAbilityIDs 只取 channel_id/enabled）。
	// 生产 30 行 abilities 的 weight 全部是 0，写入侧也恒写 0。
	//
	// 保留一个「配置了却不生效」的字段比删掉更危险：运营会以为调它有用。
	// 因此查询侧不再取它，缓存里的旧数据即使带 weight 也无人读取。
	rows, err := a.DB.Query(
		`SELECT channel_id, enabled, priority FROM abilities
		 WHERE model_name = ? AND enabled = 1 ORDER BY priority ASC, channel_id ASC`, model)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"channel_id": intOf(r, "channel_id"),
			"enabled":    intOf(r, "enabled"),
			"priority":   intOf(r, "priority"),
		})
	}
	if a.Redis != nil {
		if b, err := json.Marshal(out); err == nil {
			_ = a.Redis.SetEX(ck, AbilitiesTTLRedis, string(b))
		}
	}
	return out
}

// AbilitiesClearCache 清空 abilities 缓存（重建后调用）
//
// 只清本进程 L1；跨进程的 Redis 键按前缀扫描删除。
func (a *App) AbilitiesClearCache() {
	if a.Redis == nil {
		return
	}
	keys, err := a.Redis.Keys("abilities:*")
	if err != nil {
		return
	}
	for _, k := range keys {
		_, _ = a.Redis.Del(k)
	}
}

// RouteUseAbilities 路由是否走 abilities 物化索引（settings.route_use_abilities）
//
// 默认 0 = 原线性扫描，行为与未引入本模块时一致。
func (a *App) RouteUseAbilities() bool {
	return a.SettingGet("route_use_abilities", "0") == "1"
}

// AbilitiesRebuild 从 api_sources 全量重建 abilities 索引
//
// channelId 为 0 时重建全部源；否则只重建该源。
// 只索引启用源（status=1）。
// 返回写入的行数。
func (a *App) AbilitiesRebuild(channelID int) int {
	if a.DB == nil {
		return 0
	}
	catalog := a.AbilitiesCatalogModels()

	var rows []map[string]any
	var srcs []map[string]any
	var err error
	// 必须把 model_aliases 一起查出来：漏掉这一列，别名永远进不了索引，
	// 开着 route_use_abilities 时「配了别名仍 503」——选源第一步就被索引筛空了。
	if channelID > 0 {
		srcs, err = a.DB.Query(
			"SELECT id, status, priority, models, model_aliases FROM api_sources WHERE id = ?", channelID)
	} else {
		srcs, err = a.DB.Query(
			"SELECT id, status, priority, models, model_aliases FROM api_sources")
	}
	if err != nil {
		return 0
	}

	for _, src := range srcs {
		if intOf(src, "status") != 1 {
			continue // 只索引启用源
		}
		sid := intOf(src, "id")
		prio := intOf(src, "priority")
		models := AbilitiesExpandModels(strOf(src, "models"), catalog)
		// 模块 F：别名也要进索引，否则开了 route_use_abilities 后
		// 「用别名请求」会被索引挡在候选之外（明明有源却报 503）。
		models = AbilitiesWithAliases(models, SourceAliasMap(src))
		for _, m := range models {
			rows = append(rows, map[string]any{
				"model_name": m, "channel_id": sid, "priority": prio,
			})
		}
	}

	// 重建是「全量替换」语义：先删后插，保证下线的模型/源不会留在索引里
	if channelID > 0 {
		a.DB.Exec("DELETE FROM abilities WHERE channel_id = ?", channelID)
	} else {
		a.DB.Exec("DELETE FROM abilities")
	}
	for _, r := range rows {
		// 不再写 weight 列（2026-11-30）：该列已无消费方。
		// 列本身仍保留在表里——存量库已有该列，删列属破坏性 DDL，
		// 不在本次范围。新库建表也保留它（默认 0），保证新旧库结构一致。
		a.DB.Exec(
			`INSERT INTO abilities (model_name, channel_id, enabled, priority)
			 VALUES (?, ?, 1, ?)
			 ON DUPLICATE KEY UPDATE priority = VALUES(priority), enabled = 1`,
			r["model_name"], r["channel_id"], r["priority"])
	}
	a.AbilitiesClearCache() // 重建成功后主动失效，避免路由读到旧候选
	return len(rows)
}

// AbilitiesCatalogModels 目录里已知的全部模型名
func (a *App) AbilitiesCatalogModels() map[string]bool {
	out := map[string]bool{}
	if a.DB == nil {
		return out
	}
	rows, err := a.DB.Query("SELECT model_name FROM model_catalog")
	if err != nil {
		return out
	}
	for _, r := range rows {
		if n := strOf(r, "model_name"); n != "" {
			out[n] = true
		}
	}
	return out
}
