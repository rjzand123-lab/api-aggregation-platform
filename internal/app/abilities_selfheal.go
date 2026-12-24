// abilities 索引自愈：启动时校验启用源是否都被索引覆盖，缺失才补建，
// 避免「索引缺源导致请求静默不被选中」；不盲目全量重建以免每次重启写表。
// 详细决策记录已移入知识库与提交说明。
package app

import "log"

// AbilitiesSelfHeal 校验索引覆盖所有启用源，缺失则补建并返回补建源数量；
// 只在 route_use_abilities 开启时有意义。
func (a *App) AbilitiesSelfHeal() int {
	if a.DB == nil || !a.RouteUseAbilities() {
		return 0
	}

	// 启用源里，有哪些不在索引中
	//
	// 用 LEFT JOIN 而不是「拉两份列表在内存里比」：源可能有几百个，
	// 一次 SQL 拿到差集最直接，也不会因为分页/顺序出岔子。
	rows, err := a.DB.Query(
		`SELECT s.id, s.name FROM api_sources s
		   LEFT JOIN (SELECT DISTINCT channel_id FROM abilities) ab ON ab.channel_id = s.id
		  WHERE s.status = 1 AND ab.channel_id IS NULL
		  ORDER BY s.id`)
	if err != nil {
		log.Printf("abilities 自愈: 查询缺失源失败: %v", err)
		return 0
	}
	if len(rows) == 0 {
		return 0
	}
	if a.ModelBindingsSource() != "legacy" {
		n, err := a.RebuildAbilitiesFromBindings()
		if err != nil {
			log.Printf("abilities 自愈（绑定表）: 重建失败: %v", err)
			return 0
		}
		log.Printf("abilities 自愈（绑定表）: 补建 %d 条索引（缺失源 %d 个）", n, len(rows))
		return len(rows)
	}

	healed := 0
	for _, row := range rows {
		sid := intOf(row, "id")
		if sid <= 0 {
			continue
		}
		// 逐源重建：AbilitiesRebuild(sid) 是「只删该源再插」的语义，
		// 不会影响其它源已有的索引行。
		if n := a.AbilitiesRebuild(sid); n > 0 {
			healed++
			log.Printf("abilities 自愈: 源%d(%s) 补建 %d 条索引", sid, strOf(row, "name"), n)
		}
	}
	if healed > 0 {
		a.AbilitiesClearCache()
	}
	return healed
}
