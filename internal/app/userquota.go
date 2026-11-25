// 额外额度的对外查询接口数据组装：GET /v1/user/quota
//
// 为什么独立成文件而不是塞进 balance.go：
// balance.go 是「DeepSeek 兼容形状」的余额接口，形状被第三方挂件严格解析，
// 不能加字段；本文件是**新增**的独立接口，形状由我们自己定。
// 两者语义不同（钱 vs token 额度包），混在一个文件会让人误以为要改同一个响应。
//
// 设计原则：
//   - 只读：不写库、不触发任何结算（过期判定是读时计算，天然安全）
//   - 脱敏：不返回批次数据库 id、不返回扣费模式原始枚举、不返回他人数据
//   - 稳定：字段名一旦发布就是契约，客户端会依赖它做展示
//
// 关联：
//   - internal/app/usergrant/grantset.go   多批次集合与聚合口径
//   - internal/httpsrv/userquota.go        路由与响应输出
//   - internal/app/balance.go              /v1/user/balance（金额，与本接口互补）
package app

import (
	"aiapigo/internal/app/usergrant"
)

// UserQuotaPayload 组装 /v1/user/quota 的响应体
//
// 超级密钥（未绑定用户）没有额度概念：返回 enabled=false 的空壳，
// 而不是 404 —— 客户端轮询时拿到一个明确「你这里没有这东西」比拿到错误更好处理。
//
// userID<=0 或自用模式下同样返回空壳（自用模式没有付费运营概念）。
func (a *App) UserQuotaPayload(c *Client) map[string]any {
	empty := map[string]any{
		"enabled":      false,
		"tier_names":   "",
		"token_limit":  0,
		"token_used":   0,
		"token_remain": 0,
		"unlimited":    false,
		"percent":      0,
		"expire_at":    "",
		"status":       "none",
		"status_name":  "未设置",
		"batches":      []any{},
		"batch_count":  0,
		"active_count": 0,
	}
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return empty
	}
	uid := *c.UserID
	gs := a.UserGrantSet(uid)
	if gs.Len() == 0 {
		return empty
	}

	now := a.Now()
	act := gs.Active(now)

	out := map[string]any{
		"enabled":      true,
		"batch_count":  gs.Len(),
		"active_count": len(act),
		// 档位并集：用户当前能用哪些档（反代单独在 relay 字段里体现）
		"tier_names":   usergrant.MaskTierNames(gs.TierMask(now)),
		"tier_mask":    gs.TierMask(now),
		"token_remain": gs.RemainingTokens(now),
		"unlimited":    gs.Unlimited(now),
		"expire_at":    gs.LatestExpire(now),
		"earliest_expire": gs.EarliestExpire(now),
		// 反代权限：额度授予的反代是否当前可用（与 tier 分开，因为它是渠道类型）
		"relay_allowed": gs.HasRelay(now),
	}

	if agg := gs.Aggregate(now); agg != nil {
		out["token_limit"] = agg.TokenLimit
		out["token_used"] = agg.TokenUsed
		out["deduct_name"] = usergrant.DeductModeName(agg.DeductMode)
		out["status"] = "active"
		out["status_name"] = "生效中"
		if agg.TokenLimit > 0 {
			used := agg.TokenUsed
			if used > agg.TokenLimit {
				used = agg.TokenLimit
			}
			out["percent"] = int(used * 100 / agg.TokenLimit)
		} else {
			out["percent"] = 0
		}
	} else {
		// 有记录但全部失效：给出失效原因，让客户端能显示「已过期」而不是「无额度」
		anyEnabled, anyUnexpired := false, false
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
		case !anyUnexpired:
			out["status"], out["status_name"] = "expired", "已过期"
		default:
			out["status"], out["status_name"] = "exhausted", "已用尽"
		}
		out["token_limit"] = 0
		out["token_used"] = 0
		out["token_remain"] = 0
		out["deduct_name"] = ""
	}

	// 逐份明细：只列**有效**的份，且不带数据库 id
	//
	// 为什么不列已失效的：接口是给用户/客户端看「我现在还能用什么」，
	// 已作废的份列出来只会让人困惑「这个怎么不能用」。管理端要看全量
	// 走 user_grant_get（那里有逐批状态）。
	batches := make([]any, 0, len(act))
	for _, g := range act {
		b := map[string]any{
			"tier_names":   usergrant.MaskTierNames(g.TierMask),
			"tier_mask":    g.TierMask,
			"token_limit":  g.TokenLimit,
			"token_used":   g.TokenUsed,
			"token_remain": g.RemainingTokens(),
			"unlimited":    g.Unlimited(),
			"expire_at":    g.ExpireAt,
			"deduct_name":  usergrant.DeductModeName(g.DeductMode),
			"status":       "active",
			"status_name":  "生效中",
		}
		if g.TokenLimit > 0 {
			used := g.TokenUsed
			if used > g.TokenLimit {
				used = g.TokenLimit
			}
			b["percent"] = int(used * 100 / g.TokenLimit)
		} else {
			b["percent"] = 0
		}
		batches = append(batches, b)
	}
	out["batches"] = batches
	return out
}
