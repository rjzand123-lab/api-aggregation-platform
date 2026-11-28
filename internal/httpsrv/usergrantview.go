// 用户端「额外额度」与「等级结算说明」的只读视图。
//
// 与 adminusergrant.go 的区别：那个是管理端（可写、含内部字段），
// 这里只做只读展示，且**刻意不暴露**内部 id、原始枚举值等运维信息。
//
// 自用模式（self_use_mode）下的处理：
//   - 额外额度与「折扣/结算」本质是付费运营概念，自用模式下不展示
//   - 但接口不能 404（前端 me 路由是核心接口，整个 404 会让页面挂掉），
//     因此返回 enabled=false 的空壳，前端按「无此项」渲染
//
// 这样即使后续在公开模式新增了更多运营字段，自用模式只需在这里返回空壳，
// 不需要改前端页面结构，满足「切换自用模式后依旧能处理新增的那部分」。
package httpsrv

import (
	"net/http"
	"time"
	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// selfGrantView 用户端看到的额外额度（只读、脱敏，多批次聚合）
func (s *Server) selfGrantView(r *http.Request, uid int) map[string]any {
	empty := map[string]any{
		"exists":      false,
		"batch_count": 0,
		"tier_names":  "",
		"token_limit": 0,
		"token_used":  0,
		"token_remain": 0,
		"unlimited":   false,
		"percent":     0,
		"expire_at":   "",
		"earliest_expire": "",
		"status":      "none",
		"status_name": "",
		"deduct_name": "",
	}
	// 自用模式：整块不展示（返回空壳，前端自然不渲染）
	if s.selfUseShrink(r) {
		return empty
	}
	gs := s.App.UserGrantSet(uid)
	if gs.Len() == 0 {
		return empty
	}
	now := s.App.Now()
	agg := gs.Aggregate(now)
	if agg == nil {
		// 有记录但全部失效：告诉用户「已过期/已用尽」，而不是当成没发过
		last := gs.Grants[len(gs.Grants)-1]
		status, statusName := "exhausted", "已用尽"
		if last != nil && last.Expired(now) {
			status, statusName = "expired", "已过期"
		}
		return map[string]any{
			"exists":      true,
			"batch_count": gs.Len(),
			"tier_names":  "",
			"token_limit": 0,
			"token_used":  0,
			"token_remain": 0,
			"unlimited":   false,
			"percent":     0,
			"expire_at":   "",
			"earliest_expire": "",
			"status":      status,
			"status_name": statusName,
			"deduct_name": "",
		}
	}
	pct := 0
	if agg.TokenLimit > 0 {
		used := agg.TokenUsed
		if used > agg.TokenLimit {
			used = agg.TokenLimit
		}
		pct = int(used * 100 / agg.TokenLimit)
	}
	return map[string]any{
		"exists":      true,
		"batch_count": gs.Len(),
		"tier_names":  usergrant.MaskTierNames(agg.TierMask),
		"token_limit": agg.TokenLimit,
		"token_used":  agg.TokenUsed,
		"token_remain": gs.RemainingTokens(now),
		"unlimited":   agg.Unlimited(),
		"percent":     pct,
		"expire_at":   agg.ExpireAt,
		"earliest_expire": gs.EarliestExpire(now),
		"status":      "active",
		"status_name": "生效中",
		"deduct_name": usergrant.DeductModeName(agg.DeductMode),
		// 逐份明细：用户端也要能看「每份各剩多少、哪天到期」，
		// 否则多份额度只给一个合计数字，用户不知道哪份先失效。
		// 只列有效份（已作废的列出来只会让人困惑），且不带数据库 id（脱敏）。
		"batches": s.selfGrantBatches(gs, now),
	}
}

// selfGrantBatches 用户端逐份明细（脱敏：不含数据库 id、不含内部枚举）
func (s *Server) selfGrantBatches(gs *usergrant.GrantSet, now time.Time) []map[string]any {
	act := gs.Active(now)
	out := make([]map[string]any, 0, len(act))
	for _, g := range act {
		remain := g.RemainingTokens()
		pct := 0
		if g.TokenLimit > 0 {
			used := g.TokenUsed
			if used > g.TokenLimit {
				used = g.TokenLimit
			}
			pct = int(used * 100 / g.TokenLimit)
		}
		out = append(out, map[string]any{
			"tier_names":   usergrant.MaskTierNames(g.TierMask),
			"token_limit":  g.TokenLimit,
			"token_used":   g.TokenUsed,
			"token_remain": remain,
			"unlimited":    g.Unlimited(),
			"percent":      pct,
			"expire_at":    g.ExpireAt,
			"deduct_name":  usergrant.DeductModeName(g.DeductMode),
			"remark":       g.Remark,
		})
	}
	return out
}

// levelBillingDoc 等级结算机制说明（用户端「我的」页文档用）
//
// 全部数值由后端下发，前端不硬编码：调倍率时只改 usergrant/level.go 一处。
func (s *Server) levelBillingDoc(r *http.Request) map[string]any {
	if s.selfUseShrink(r) {
		// 自用模式没有「等级/计费」概念，返回空壳让前端整块跳过
		return map[string]any{"enabled": false}
	}
	names := []string{
		app.LevelName(0), app.LevelName(1), app.LevelName(2),
		app.LevelName(3), app.LevelName(4),
	}
	return map[string]any{
		"enabled": true,
		"levels":  usergrant.LevelFactorNames(names),
		// 跨档倍率表（2026-11-27 新口径）：等级折扣已废弃，改为「越档加价」。
		//
		// 不跨档 = 原价；跨 1/2/3 档 = ×1.3/×1.6/×2.0。数值由
		// app.CrossTierFactorTable 提供（与计费用的 crossTierFactors 同源），
		// 前端不硬编码，避免展示一份、实际收另一份。
		"cross_tier": app.CrossTierFactorTable(),
		"notes": []string{
			"任何等级都可以调用全部档位的模型；调用自己档位内的模型按原价结算。",
			"调用高于自身等级的档位时，按「跨了几档」加价：跨 1 档 ×1.3、跨 2 档 ×1.6、跨 3 档 ×2.0。",
			"若同时持有额外额度，额度包的扣费模式仍生效，但跨档加价的部分不打折。",
		},
		"peak_hours": "工作日 09:00-12:00、14:00-18:00 为高峰时段；周末与法定节假日全天空闲时段。",
	}
}

// 说明：错误码解释表已迁至 errcodes.go 的 errCodeTable（包级单一来源）。
// 原来这里手写了一份，与 clientAPIError 的实际调用点长期漂移
// （文档写 404 model_not_found 实际返回 400；文档写 504 upstream_timeout
// 全仓没有产生点；真实会返回的 key_type_mismatch 等表里没有）。
// 现在文档与返回都从 errCodeTable 取，改一处即两边同步。

// userDocs 用户文档：等级结算机制 + 错误码解释
//
// 需求：这两份说明「用户登录之后才能看」——放首页等于对未注册访客
// 公开运营规则，而登录后看则能结合该用户自己的等级给出针对性说明。
//
// 自用模式：整块返回 enabled=false（自用场景没有等级与计费概念）。
func (s *Server) userDocs(w http.ResponseWriter, r *http.Request) {
	billing := s.levelBillingDoc(r)
	resp := map[string]any{
		"billing": billing,
		"errors":  apiErrorDocs(),
	}
	// 自用模式下错误码仍有意义（用户仍会拿到 4xx/5xx），但等级结算没有
	if enabled, _ := billing["enabled"].(bool); !enabled {
		resp["billing"] = map[string]any{"enabled": false}
	}
	apiOK(w, resp)
}
