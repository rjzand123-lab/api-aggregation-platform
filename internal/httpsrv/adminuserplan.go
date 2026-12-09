// 管理端「档位月卡」接口（2026-12-05）。
//
// ## 为什么与 user_grant_* 分开
//
// 两者是**两条独立的商业通道**：
//
//	user_grant_*  额度包（Token Plan）—— 带 token 量，扣包不扣钱
//	user_plan_*   档位月卡            —— 只授予档位，不带 token 量
//
// 混在同一组路由里，管理员填「额度」时会分不清这次填的是 token 数
// 还是月卡天数；而一旦把月卡错填成额度包，会直接产生
// 「token_limit=0 → 永远 active → 永远不扣余额」的漏钱口子
// （见 app/migrate_tierplans.go 文件头）。
//
// ## 安全边界
//
//   - user_id 必须是正整数且用户真实存在
//   - tier_mask 只接受 1..15（bit0-3 四档），超范围拒绝而不是截断
//   - expire_days 钳到 0..3650（0 = 永不过期）
//   - plan_id 必须属于该用户（防越权改别人的月卡）
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// adminUserPlan 档位月卡管理
func (s *Server) adminUserPlan(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "user_plan_get":
		s.planGet(w, r)
	case "user_plan_add":
		s.planAdd(w, r)
	case "user_plan_del":
		s.planDel(w, r)
	default:
		apiErr(w, "未知路由", 404)
	}
}

// planGet 读某用户的全部档位月卡 + 当前生效档位
func (s *Server) planGet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	user, err := s.App.UserByID(uid)
	if err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}
	apiOK(w, map[string]any{
		"plans": s.planRows(uid),
		// 当前生效档位（0..3）：月卡与密钥并集后的结果，
		// 管理员据此判断「他现在的跨档倍率基准是第几档」
		"effective_tier": s.App.TierPlanMask(uid),
		"level":          appInt(user, "level"),
		"level_name":     app.LevelName(appInt(user, "level")),
		"tier_names": []map[string]any{
			{"v": 0, "name": "初级", "bit": 1},
			{"v": 1, "name": "中级", "bit": 2},
			{"v": 2, "name": "高级", "bit": 4},
			{"v": 3, "name": "最高", "bit": 8},
		},
	})
}

// planAdd 给用户加一张档位月卡（追加，不覆盖已有月卡）
func (s *Server) planAdd(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if user, err := s.App.UserByID(uid); err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}
	mask := appInt(body, "tier_mask")
	// 只接受 bit0-3：月卡不含专享位（那是贡献者身份派生的，见 tiers.go），
	// 超范围直接拒绝而不是截断——截断会让管理员以为发成功了。
	if mask <= 0 || mask&^app.TierMaskUserEditable != 0 {
		apiErr(w, "档位取值非法（只能是初级/中级/高级/最高）", 400)
		return
	}
	days := appInt(body, "expire_days")
	if days < 0 {
		days = 0
	}
	if days > 3650 {
		days = 3650
	}
	remark := strOf(body, "remark")
	if remark == "" {
		remark = "管理员发放"
	}
	if err := s.App.TierPlanAdd(uid, mask, s.App.TierPlanExpireAt(days), "", remark); err != nil {
		serverErr(w, r, "admin_tier_plan", "发放失败，请稍后重试", err)
		return
	}
	apiOK(w, map[string]any{"plans": s.planRows(uid)})
}

// planDel 删除指定月卡（需传 plan_id，且必须属于该用户）
//
// 必须带 plan_id：不传就删全部太容易误操作，而月卡是收过钱的东西。
func (s *Server) planDel(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	planID := appInt(body, "plan_id")
	if uid <= 0 || planID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 带 user_id 条件：防越权删别人的月卡（与额度包的 grantDel 同一口径）
	affected, _, err := s.App.DB.Exec(
		"DELETE FROM user_tier_plans WHERE id = ? AND user_id = ?", planID, uid)
	if err != nil {
		apiErr(w, "删除失败", 500)
		return
	}
	// 一行都没删 = plan_id 不属于该用户或已被删：必须报错，
	// 否则前端照常提示「已删除」，管理员会以为收过钱的月卡被回收了。
	if affected == 0 {
		apiErr(w, "月卡不存在", 404)
		return
	}
	s.App.TierPlanInvalidate(uid)
	apiOK(w, map[string]any{"plans": s.planRows(uid)})
}

// planRows 读某用户全部月卡（管理端展示用）
func (s *Server) planRows(uid int) []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT id, tier_mask, expire_at, enabled, order_no, remark, created_at
		 FROM user_tier_plans WHERE user_id = ? ORDER BY id DESC`, uid)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		mask := intOfAny(row, "tier_mask")
		out = append(out, map[string]any{
			"id":         intOfAny(row, "id"),
			"tier_mask":  mask,
			"tier_name":  app.TierName(app.SingleTierOf(mask)),
			"expire_at":  strOf(row, "expire_at"),
			"enabled":    intOfAny(row, "enabled"),
			"order_no":   strOf(row, "order_no"),
			"remark":     strOf(row, "remark"),
			"created_at": strOf(row, "created_at"),
		})
	}
	return out
}
