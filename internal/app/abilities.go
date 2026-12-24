// abilities 物化索引：模型×渠道 可用性索引（路由加速用）
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"log"
	"strings"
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
	// 详细决策记录已移入知识库与提交说明。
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
	if a.ModelBindingsSource() != "legacy" {
		n, err := a.RebuildAbilitiesFromBindings()
		if err != nil {
			log.Printf("abilities 重建（绑定表）失败: %v", err)
			return 0
		}
		return n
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
		// weight 已不参与调度：写入恒写 0，存量非 0 在下方统一清零（保留列，不删列）。
		a.DB.Exec(
			`INSERT INTO abilities (model_name, channel_id, enabled, priority, weight)
			 VALUES (?, ?, 1, ?, 0)
			 ON DUPLICATE KEY UPDATE priority = VALUES(priority), enabled = 1, weight = 0`,
			r["model_name"], r["channel_id"], r["priority"])
	}
	a.DB.Exec("UPDATE abilities SET weight = 0 WHERE weight <> 0")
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

// ---- 合并自 abilities_part2.go ----

// 本文件由 abilities.go 按职责拆分而来（原文件超 200 行硬上限）。

// AbilitiesExpandModels 展开一个源的模型列表
// 详细决策记录已移入知识库与提交说明。
func AbilitiesExpandModels(models string, catalog map[string]bool) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)

	appendModel := func(m string) {
		if m == "" || seen[m] {
			return
		}
		seen[m] = true
		out = append(out, m)
	}

	// ① 先按 JSON 数组解析（models 列的规范格式）
	var list []string
	trimmed := strings.TrimSpace(models)
	if strings.HasPrefix(trimmed, "[") {
		var parsed []string
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			list = parsed
		}
	}
	// ② 不是 JSON 才退回「逗号/换行/空白分隔」
	if list == nil {
		list = strings.FieldsFunc(models, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
		})
	}

	for _, part := range list {
		m := strings.TrimSpace(part)
		if m == "" {
			continue
		}
		if m == "*" {
			// 透传源：目录里所有模型都可用
			for name := range catalog {
				appendModel(name)
			}
			continue
		}
		appendModel(m)
	}
	return out
}

// SelectorAbilityIDs 某模型的 abilities 候选渠道 id 集合
//
// 返回 (id集合, 是否有索引数据)。第二个返回值用来区分
// 「索引里没有该模型」与「索引本身为空」——调用方据此决定是否回退线性扫描。
func (a *App) SelectorAbilityIDs(model string) (map[int]bool, bool) {
	rows := a.AbilitiesLookup(model)
	if len(rows) == 0 {
		return nil, false
	}
	ids := make(map[int]bool, len(rows))
	for _, r := range rows {
		cid := intOf(r, "channel_id")
		if cid > 0 && intOf(r, "enabled") == 1 {
			ids[cid] = true
		}
	}
	if len(ids) == 0 {
		return nil, false
	}
	return ids, true
}
