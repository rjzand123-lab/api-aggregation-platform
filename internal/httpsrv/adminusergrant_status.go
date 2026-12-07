// 用户额度状态的「批量聚合」（用户列表用），从 adminusergrant_view.go 拆出。
//
// 为什么单独成文件：adminusergrant_view.go 加完 kind 字段后 273 行，
// 超 240 死线。拆分依据是职责而不是行数——view 文件回答「某一批/某个用户的
// 额度长什么样」，本文件回答「一次性把几百个用户的状态都算出来」，
// 两者的调用场景（详情页 vs 列表页）与性能考量完全不同。
//
// 为什么必须批量：用户列表可能有几百行，逐用户调 UserGrantSet 会变成
// N+1 查询（即使有缓存，首次加载仍会打几百次 DB）。全表查一次然后
// 内存分组，是列表页的正确做法。
package httpsrv

import (
	"aiapigo/internal/app/usergrant"
)

// grantStatusByUser 批量查所有用户的额度状态（用户列表用）
//
// 返回 map[userID]map[...]，缺失的用户就是「没有额度」。
//
// 多批次：同一用户的多行先分组，再按「有效批次」聚合出状态。
// 状态判定与 grantView 保持同一口径（生效中优先，其次按失效原因）。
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
	// kind 也读出来：状态聚合不直接用它，但保持与 store.go 的
	// 查询列一致，避免将来在这里加「付费包是否有效」判定时又漏一列。
	// pause_state 必须读：列表页的「已暂停」徽标就靠它。漏读会让被停用的
	// 账号在列表里显示成「已用尽」，管理员按「卖新包」处理，而正确动作是
	// 核实后恢复。
	rows, err := s.App.DB.Query(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, pause_state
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
			Kind:       usergrant.NormalizeGrantKind(strOf(row, "kind")),
			Enabled:    intOfAny(row, "enabled") == 1,
			Paused:     intOfAny(row, "pause_state") == 1,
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
			anyEnabled, anyUnexpired, anyPaused := false, false, false
			for _, g := range grouped[uid] {
				if g.Enabled {
					anyEnabled = true
					if !g.Expired(now) {
						anyUnexpired = true
						if g.Paused {
							anyPaused = true
						}
					}
				}
			}
			switch {
			case !anyEnabled:
				status, statusName = "off", "已停用"
			case !anyUnexpired:
				status, statusName = "expired", "已过期"
			case anyPaused:
				status, statusName = "paused", "已暂停"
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
