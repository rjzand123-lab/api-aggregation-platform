// abilities 索引的自愈（启动时校验 + 补建）。
//
// 为什么需要它（2026-11-28 线上问题）：
//
//	abilities 表是「模型 × 渠道」的物化索引，开着 route_use_abilities 时
//	选源第一步就用它把候选筛小（见 selector.go 的 SourceCandidates）。
//	而 AbilitiesRebuild 只在**保存源**（sourcemanage_write.go）与
//	**审核通过贡献**（contrib_review.go）时触发。
//
//	于是任何「在索引机制之前就存在、之后再没被保存过」的源，永远不会
//	出现在索引里。开着 route_use_abilities 时表现为：
//
//	  源是启用的、密钥是启用的、模型也配了、优先级还最高，
//	  但请求一次都不会打到它（request_logs 里 0 条记录）——
//	  没有任何报错，只是静默不被选中。
//
//	实测现场：Trae（id=66）priority=2 本该排第一，但 abilities 里
//	连一条 channel_id=66 都没有，于是 7 把密钥 last_used 全是 NULL。
//
// 修法：启动时做一次「覆盖性校验」——不盲目全量重建（那会在每次重启
// 都写一遍表），只在发现「启用源存在但索引里没有」时才补建。
package app

import "log"

// AbilitiesSelfHeal 校验索引是否覆盖了所有启用源，缺失则补建
//
// 返回补建的源数量（0 表示索引完整，未做任何写入）。
//
// 只在 route_use_abilities 开启时才有意义：关着的时候选源走线性扫描，
// 索引缺不漏都不影响路由，没必要为它写库。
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
