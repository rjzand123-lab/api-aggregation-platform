// 用户端「额外额度」与「等级结算说明」的只读视图。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
	"net/http"
	"strings"
	"time"
)

// selfGrantView 用户端看到的额外额度（只读、脱敏，多批次聚合）
func (s *Server) selfGrantView(r *http.Request, uid int) map[string]any {
	empty := map[string]any{
		"exists":          false,
		"batch_count":     0,
		"tier_names":      "",
		"token_limit":     0,
		"token_used":      0,
		"token_remain":    0,
		"unlimited":       false,
		"percent":         0,
		"expire_at":       "",
		"earliest_expire": "",
		"status":          "none",
		"status_name":     "",
		"deduct_name":     "",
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
			"exists":          true,
			"batch_count":     gs.Len(),
			"tier_names":      "",
			"token_limit":     0,
			"token_used":      0,
			"token_remain":    0,
			"unlimited":       false,
			"percent":         0,
			"expire_at":       "",
			"earliest_expire": "",
			"status":          status,
			"status_name":     statusName,
			"deduct_name":     "",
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
		"exists":          true,
		"batch_count":     gs.Len(),
		"tier_names":      usergrant.MaskTierNames(agg.TierMask),
		"token_limit":     agg.TokenLimit,
		"token_used":      agg.TokenUsed,
		"token_remain":    gs.RemainingTokens(now),
		"unlimited":       agg.Unlimited(),
		"percent":         pct,
		"expire_at":       agg.ExpireAt,
		"earliest_expire": gs.EarliestExpire(now),
		"status":          "active",
		"status_name":     "生效中",
		"deduct_name":     usergrant.DeductModeName(agg.DeductMode),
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
	// 两级（2026-12-04）：免费 / 付费
	names := []string{app.LevelName(app.LevelFree), app.LevelName(app.LevelPaid)}
	return map[string]any{
		"enabled": true,
		"levels":  usergrant.LevelFactorNames(names),
		// 跨档倍率表：2026-12-04 起**全部为原价**（倍率已取消）。
		//
		// 仍下发这张表而不是删掉字段：前端有渲染逻辑依赖它，
		// 返回空表会出现空白区块；「全部原价」是用户看得懂的话。
		// 数值由 app.CrossTierFactorTable 提供，与计费同源。
		"cross_tier": app.CrossTierFactorTable(),
		"notes": []string{
			"平台有两条计费通道：余额（按量付费）与 Token Plan（额度包）。",
			"余额通道按模型单价扣余额，用多少扣多少，不设期限。",
			"Token Plan 通道扣额度包里的量，**不扣余额**；包用完或到期后自动回落到余额通道。",
			"两条通道互斥：一次调用只走其中一条，不会重复扣费。",
			"调用任何档位的模型都是原价，不再按跨档加价。",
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
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 usergrantview_part2.go ----

// 本文件由 usergrantview.go 按职责拆分而来（原文件超 200 行硬上限）。

// annotateExtraGrant 在响应头里标注「本次调用是否用到了额外额度、额度还剩多少」
// 详细决策记录已移入知识库与提交说明。
func (s *Server) annotateExtraGrant(w http.ResponseWriter, c *app.Client, src map[string]any) {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return
	}
	gs := s.App.UserGrantSet(*c.UserID)
	if gs.Len() == 0 {
		return
	}
	// 本次是否真的用到了额外额度（看实际选中的源档位）
	usedExtra := s.App.UsedExtraTier(c, intOfAny(src, "id"))
	if usedExtra {
		w.Header().Set("X-Extra-Grant-Used", "1")
	} else {
		w.Header().Set("X-Extra-Grant-Used", "0")
	}

	now := s.App.Now()
	agg := gs.Aggregate(now)
	status := "active"
	notice := ""
	if agg == nil {
		// 全部批次都失效：区分「过期」与「用尽」给用户看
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
			status = "off"
			notice = "额外额度已停用，已回落到原等级档位"
		case !anyUnexpired:
			status = "expired"
			notice = "额外额度已过期，已回落到原等级档位"
		default:
			status = "exhausted"
			notice = "额外额度已用尽，已回落到原等级档位；如需继续使用高档模型请联系管理员"
		}
	} else {
		// 生效中：剩余量很少时提前提醒（避免「突然不能用」的困惑）
		if rem := gs.RemainingTokens(now); rem >= 0 {
			w.Header().Set("X-Extra-Grant-Remain", app.Itoa64(rem))
			// 剩余不足 5% 时给提示（按各有效批次上限之和算基准）
			if total := gs.TotalLimit(now); total > 0 && rem*100 < total*5 {
				notice = "额外额度即将用尽（剩余 " + app.Itoa64(rem) + " token）"
			}
		} else {
			w.Header().Set("X-Extra-Grant-Remain", "-1")
		}
		// 谷价版在高峰时段不可用、本次没走包（走了余额或拒绝）时，必须
		// 明确告诉用户原因——否则他白天调用失败或扣了余额，只会以为是
		// 额度包坏了。判据与扣减侧同源（BillingIsPeak + 是否持有谷价包）。
		if agg != nil && s.App.BillingIsPeak(nil) && s.App.HasUsableValleyOnly(*c.UserID, now) {
			notice = "谷价版额度包在高峰时段不可用，本次调用已按量计费（从余额扣除）；请谷时再使用额度包"
			status = "valley_peak"
		}
		// 有批次即将到期时也提醒：这是多批次后新增的信息，
		// 用户需要知道「哪一份先失效」才不会觉得额度凭空变少
		if earliest := gs.EarliestExpire(now); earliest != "" && notice == "" {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", earliest, now.Location()); err == nil {
				if d := t.Sub(now); d > 0 && d < 72*time.Hour {
					notice = "有一份额外额度将在 " + earliest + " 到期"
				}
			}
		}
	}
	w.Header().Set("X-Extra-Grant-Status", status)
	if notice != "" {
		// 中文提示不能直接放 header（HTTP 头只允许 ASCII）：
		// 这里做 URL 编码，客户端可按需解码；不解码也不会导致请求失败。
		w.Header().Set("X-Extra-Grant-Notice", urlEncode(notice))
	}
}

// urlEncode 把中文提示编码成可安全放进 HTTP 头的 ASCII 串
func urlEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte("0123456789ABCDEF"[c>>4])
		b.WriteByte("0123456789ABCDEF"[c&0x0F])
	}
	return b.String()
}
