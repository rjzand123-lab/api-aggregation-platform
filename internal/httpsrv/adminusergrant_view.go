// 用户额外额度的「视图层」：库内额度 → 前端展示结构。
//
// 与 adminusergrant.go（路由与写操作）分开的原因：展示逻辑要处理
// 状态判定（生效中/已用尽/已过期/已停用）、百分比、剩余量等一堆分支，
// 与增删改混在一个文件里会迅速膨胀并互相干扰。
package httpsrv

import (
	"aiapigo/internal/app/usergrant"
)

// grantView 额度 → 前端展示结构（nil 时返回空壳，前端不用判 null）
//
// 关键字段 status 必须由服务端算好：前端自己判「过期/用尽」很容易与后端
// 口径不一致（例如前端用浏览器本地时间判过期，跨时区就错）。
func (s *Server) grantView(uid int, g *usergrant.Grant) map[string]any {
	out := map[string]any{
		"exists":       false,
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
		"enabled":      false,
		"expired":      false,
		"exhausted":    false,
		// status 取值：none 无额度 / off 已停用 / expired 已过期 /
		// exhausted 已用尽 / active 生效中
		"status": "none",
		"status_name": "未设置",
	}
	if g == nil {
		return out
	}
	expired := g.Expired(s.App.Now())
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

	out["exists"] = true
	out["tier_mask"] = g.TierMask
	out["tier_names"] = usergrant.MaskTierNames(g.TierMask)
	out["token_limit"] = g.TokenLimit
	out["token_used"] = g.TokenUsed
	out["unlimited"] = g.Unlimited()
	out["percent"] = pct
	out["deduct_mode"] = int(g.DeductMode)
	out["deduct_name"] = usergrant.DeductModeName(g.DeductMode)
	out["expire_at"] = g.ExpireAt
	out["enabled"] = g.Enabled
	out["expired"] = expired
	out["exhausted"] = g.Exhausted()
	out["status"] = status
	out["status_name"] = statusName
	// 剩余 token：不限量时回 -1，前端显示「不限量」而不是 0
	out["token_remain"] = remain
	return out
}

// grantStatusByUser 批量查所有用户的额外额度状态（用户列表用）
//
// 为什么单独一次全表查而不是逐用户调 UserGrant：用户列表可能有几百行，
// 逐用户查会变成 N+1（即使有缓存，首次加载仍会打几百次 DB）。
// 全表查一次然后内存 join，是列表页的正确做法。
//
// 返回 map[userID]map[...]，缺失的用户就是「没有额度」。
func (s *Server) grantStatusByUser() map[int]map[string]any {
	out := map[int]map[string]any{}
	if s.App.DB == nil {
		return out
	}
	rows, err := s.App.DB.Query(
		`SELECT user_id, tier_mask, token_limit, token_used, expire_at, enabled
		 FROM user_extra_grants`)
	if err != nil {
		// 表还没建（迁移未跑）时不能 500 掉整个用户列表：额度标识只是附加信息
		return out
	}
	now := s.App.Now()
	for _, row := range rows {
		uid := intOfAny(row, "user_id")
		if uid <= 0 {
			continue
		}
		g := &usergrant.Grant{
			UserID:     uid,
			TierMask:   intOfAny(row, "tier_mask"),
			TokenLimit: int64(intOfAny(row, "token_limit")),
			TokenUsed:  int64(intOfAny(row, "token_used")),
			Enabled:    intOfAny(row, "enabled") == 1,
		}
		if v := row["expire_at"]; v != nil {
			g.ExpireAt = strOf(row, "expire_at")
		}
		expired := g.Expired(now)
		status, statusName := "active", "生效中"
		switch {
		case !g.Enabled:
			status, statusName = "off", "已停用"
		case expired:
			status, statusName = "expired", "已过期"
		case g.Exhausted():
			status, statusName = "exhausted", "已用尽"
		}
		out[uid] = map[string]any{
			"status":       status,
			"status_name":  statusName,
			"tier_names":   usergrant.MaskTierNames(g.TierMask),
			"token_remain": g.RemainingTokens(),
		}
	}
	return out
}
