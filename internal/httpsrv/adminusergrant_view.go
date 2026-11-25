// 用户额外额度的「视图层」：库内额度 → 前端展示结构（多批次版）。
//
// 与 adminusergrant.go（路由与写操作）分开的原因：展示逻辑要处理
// 状态判定（生效中/已用尽/已过期/已停用）、百分比、剩余量等一堆分支，
// 与增删改混在一个文件里会迅速膨胀并互相干扰。
//
// 改造要点（2026-11-25）：一个用户可有多份额度，因此提供两个视图：
//
//	grantView         聚合视图（各批之和），给「概览」用
//	grantBatchesView  逐批视图，给「管理明细」用
//
// 聚合视图的 TokenLimit/TokenUsed 是**各有效批次之和**，不是某一份的值；
// 这样「剩 200 + 新发 100万」会显示成「共 100万零 200」，符合直觉。
package httpsrv

import (
	"aiapigo/internal/app/usergrant"
)

// grantView 额度集合 → 聚合展示结构
//
// 关键字段 status 必须由服务端算好：前端自己判「过期/用尽」很容易与后端
// 口径不一致（例如前端用浏览器本地时间判过期，跨时区就错）。
func (s *Server) grantView(uid int, gs *usergrant.GrantSet) map[string]any {
	out := map[string]any{
		"exists":       false,
		"batch_count":  0,
		"active_count": 0,
		"tier_mask":    0,
		"tier_names":   "",
		"token_limit":  0,
		"token_used":   0,
		"token_remain": 0,
		"unlimited":    false,
		"percent":      0,
		"deduct_mode":  int(usergrant.DefaultDeductMode),
		"deduct_name":  usergrant.DeductModeName(usergrant.DefaultDeductMode),
		"expire_at":    "",
		"earliest_expire": "",
		"enabled":      false,
		"expired":      false,
		"exhausted":    false,
		// status 取值：none 无额度 / off 已停用 / expired 已过期 /
		// exhausted 已用尽 / active 生效中
		"status": "none",
		"status_name": "未设置",
	}
	if gs == nil || gs.Len() == 0 {
		return out
	}
	now := s.App.Now()
	act := gs.Active(now)

	out["exists"] = true
	out["batch_count"] = gs.Len()
	out["active_count"] = len(act)
	out["tier_mask"] = gs.TierMask(now)
	out["tier_names"] = usergrant.MaskTierNames(gs.TierMask(now))
	out["unlimited"] = gs.Unlimited(now)
	out["token_remain"] = gs.RemainingTokens(now)
	out["earliest_expire"] = gs.EarliestExpire(now)

	if agg := gs.Aggregate(now); agg != nil {
		out["token_limit"] = agg.TokenLimit
		out["token_used"] = agg.TokenUsed
		out["deduct_mode"] = int(agg.DeductMode)
		out["deduct_name"] = usergrant.DeductModeName(agg.DeductMode)
		out["expire_at"] = agg.ExpireAt
		out["enabled"] = true
		out["status"] = "active"
		out["status_name"] = "生效中"
		// 百分比：有上限才算（不限量时无意义）
		if agg.TokenLimit > 0 {
			used := agg.TokenUsed
			if used > agg.TokenLimit {
				used = agg.TokenLimit
			}
			out["percent"] = int(used * 100 / agg.TokenLimit)
		}
		return out
	}

	// 有记录但没有任何有效批次：给出「为什么都失效了」
	//
	// 优先级：停用 > 过期 > 用尽。一个用户可能同时有多种失效原因
	// （旧批过期 + 新批用尽），这里报告「最早发生的那一类」即可，
	// 逐批的精确状态在 grantBatchesView 里。
	anyEnabled := false
	anyUnexpired := false
	for _, g := range gs.Grants {
		if g == nil {
			continue
		}
		if g.Enabled {
			anyEnabled = true
			if !g.Expired(now) {
				anyUnexpired = true
			}
		}
	}
	switch {
	case !anyEnabled:
		out["status"], out["status_name"] = "off", "已停用"
		out["enabled"] = false
	case !anyUnexpired:
		out["status"], out["status_name"] = "expired", "已过期"
		out["expired"] = true
	default:
		out["status"], out["status_name"] = "exhausted", "已用尽"
		out["exhausted"] = true
	}
	// 失效时仍展示「最后一次的配置」，便于管理员判断要不要续发
	last := gs.Grants[len(gs.Grants)-1]
	if last != nil {
		out["tier_mask"] = last.TierMask
		out["tier_names"] = usergrant.MaskTierNames(last.TierMask)
		out["token_limit"] = last.TokenLimit
		out["token_used"] = last.TokenUsed
		out["expire_at"] = last.ExpireAt
		out["deduct_mode"] = int(last.DeductMode)
		out["deduct_name"] = usergrant.DeductModeName(last.DeductMode)
	}
	return out
}

// grantBatchesView 逐批明细（管理端「这批还剩多少、什么时候到期」）
//
// 每行带自己的 status：前端据此渲染「生效中/已用尽/已过期/已停用」徽标，
// 并决定显示哪些操作按钮（已过期的批次只能删，不能清零）。
func (s *Server) grantBatchesView(uid int) []map[string]any {
	gs := s.App.UserGrantSet(uid)
	out := make([]map[string]any, 0, gs.Len())
	if gs.Len() == 0 {
		return out
	}
	now := s.App.Now()
	for _, g := range gs.Grants {
		if g == nil {
			continue
		}
		expired := g.Expired(now)
		remain := g.RemainingTokens()
		pct := 0
		if g.TokenLimit > 0 {
			used := g.TokenUsed
			if used > g.TokenLimit {
				used = g.TokenLimit
			}
			pct = int(used * 100 / g.TokenLimit)
		}
		status, statusName := "active", "生效中"
		switch {
		case !g.Enabled:
			status, statusName = "off", "已停用"
		case expired:
			status, statusName = "expired", "已过期"
		case g.Exhausted():
			status, statusName = "exhausted", "已用尽"
		}
		out = append(out, map[string]any{
			"id":          g.ID,
			"tier_mask":   g.TierMask,
			"tier_names":  usergrant.MaskTierNames(g.TierMask),
			"token_limit": g.TokenLimit,
			"token_used":  g.TokenUsed,
			"token_remain": remain,
			"unlimited":   g.Unlimited(),
			"percent":     pct,
			"deduct_mode": int(g.DeductMode),
			"deduct_name": usergrant.DeductModeName(g.DeductMode),
			"expire_at":   g.ExpireAt,
			"enabled":     g.Enabled,
			"expired":     expired,
			"exhausted":   g.Exhausted(),
			"status":      status,
			"status_name": statusName,
			"remark":      g.Remark,
			"created_at":  "", // 需要时再补；当前表有该列但 Grant 未取，避免多一次转换
		})
	}
	return out
}

// grantStatusByUser 批量查所有用户的额度状态（用户列表用）
//
// 为什么单独一次全表查而不是逐用户调 UserGrantSet：用户列表可能有几百行，
// 逐用户查会变成 N+1（即使有缓存，首次加载仍会打几百次 DB）。
// 全表查一次然后内存分组，是列表页的正确做法。
//
// 返回 map[userID]map[...]，缺失的用户就是「没有额度」。
//
// 多批次：同一用户的多行先分组，再按「有效批次」聚合出状态。
// 状态判定与 grantView 保持同一口径（生效中优先，其次按失效原因）。
func (s *Server) grantStatusByUser() map[int]map[string]any {
	out := map[int]map[string]any{}
	if s.App.DB == nil {
		return out
	}
	rows, err := s.App.DB.Query(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled
		 FROM user_extra_grant_batches`)
	if err != nil {
		// 表还没建（迁移未跑）时不能 500 掉整个用户列表：额度标识只是附加信息
		return out
	}
	now := s.App.Now()
	grouped := map[int][]*usergrant.Grant{}
	order := make([]int, 0, 16)
	for _, row := range rows {
		uid := intOfAny(row, "user_id")
		if uid <= 0 {
			continue
		}
		g := &usergrant.Grant{
			ID:         intOfAny(row, "id"),
			UserID:     uid,
			TierMask:   intOfAny(row, "tier_mask"),
			TokenLimit: int64(intOfAny(row, "token_limit")),
			TokenUsed:  int64(intOfAny(row, "token_used")),
			DeductMode: usergrant.NormalizeDeductMode(intOfAny(row, "deduct_mode")),
			Enabled:    intOfAny(row, "enabled") == 1,
		}
		if v := row["expire_at"]; v != nil {
			g.ExpireAt = strOf(row, "expire_at")
		}
		if _, seen := grouped[uid]; !seen {
			order = append(order, uid)
		}
		grouped[uid] = append(grouped[uid], g)
	}

	for _, uid := range order {
		gs := usergrant.NewGrantSet(grouped[uid])
		act := gs.Active(now)
		status, statusName := "active", "生效中"
		if len(act) == 0 {
			anyEnabled, anyUnexpired := false, false
			for _, g := range grouped[uid] {
				if g.Enabled {
					anyEnabled = true
					if !g.Expired(now) {
						anyUnexpired = true
					}
				}
			}
			switch {
			case !anyEnabled:
				status, statusName = "off", "已停用"
			case !anyUnexpired:
				status, statusName = "expired", "已过期"
			default:
				status, statusName = "exhausted", "已用尽"
			}
		}
		out[uid] = map[string]any{
			"status":       status,
			"status_name":  statusName,
			"tier_names":   usergrant.MaskTierNames(gs.TierMask(now)),
			"token_remain": gs.RemainingTokens(now),
			"batch_count":  gs.Len(),
			"active_count": len(act),
		}
	}
	return out
}
