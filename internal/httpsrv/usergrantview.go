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

// apiErrorDocs 错误码解释表（用户端展示用）
//
// 为什么由后端下发：错误码是后端产生的，前端硬编码一份说明必然漂移
// （新增错误码时前端不知道，用户只看到一个陌生 code）。这里作为唯一来源，
// 前端渲染成表格即可。
//
// 覆盖范围：本项目实际会返回给客户端的全部错误码（含 OpenAI 兼容类型名）。
func (s *Server) apiErrorDocs() []map[string]any {
	return []map[string]any{
		{"code": 400, "type": "invalid_request_error", "msg": "请求体不合法或缺少必填字段（如 messages 为空、JSON 解析失败）"},
		{"code": 401, "type": "invalid_api_key", "msg": "密钥无效、已被删除，或所属用户已被禁用"},
		{"code": 402, "type": "insufficient_user_quota", "msg": "账户余额不足，请充值后再试"},
		{"code": 403, "type": "quota_exceeded", "msg": "密钥累计消费已达封顶，或该模型超出当前等级/额外额度权限"},
		{"code": 403, "type": "model_not_allowed", "msg": "当前密钥档位无权调用该模型"},
		{"code": 404, "type": "model_not_found", "msg": "模型不存在或未在任何可用源上配置"},
		{"code": 429, "type": "rate_limit_exceeded", "msg": "已达今日请求上限，或上游限流（稍后自动恢复）"},
		{"code": 500, "type": "internal_error", "msg": "服务端内部错误，可稍后重试"},
		{"code": 502, "type": "upstream_error", "msg": "上游返回异常，已自动尝试其它源仍失败"},
		{"code": 503, "type": "no_source_available", "msg": "没有可用的 API 源（可能全部禁用、限流或额度耗尽）"},
		{"code": 504, "type": "upstream_timeout", "msg": "上游响应超时"},
	}
}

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
		"errors":  s.apiErrorDocs(),
	}
	// 自用模式下错误码仍有意义（用户仍会拿到 4xx/5xx），但等级结算没有
	if enabled, _ := billing["enabled"].(bool); !enabled {
		resp["billing"] = map[string]any{"enabled": false}
	}
	apiOK(w, resp)
}
