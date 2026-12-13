// 用户端「邀请中心」：拿自己的邀请码、链接、已邀请人数与累计返利。
//
// 只读、只返回**本人**数据（uid 来自会话，不接受任何外部 id 参数），
// 因此不存在水平越权：别人无法用这个接口查到你邀请了多少人。
package httpsrv

import (
	"net/http"
)

// userInviteHandler 处理 route=invite
func userInviteHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	code := s.App.InviteCodeOf(uid)

	// 已邀请人数：按 users.inviter_id 实时统计（不缓存，数据量小且要准）
	var invited int
	if row, _ := s.App.DB.QueryRow(
		"SELECT COUNT(*) AS n FROM users WHERE inviter_id = ?", uid); row != nil {
		invited = intOfAny(row, "n")
	}
	// 累计返利：只统计仍有效的（revoked 的已被退款扣回，不能再展示成收益）
	var rebateSum float64
	if row, _ := s.App.DB.QueryRow(
		"SELECT COALESCE(SUM(amount),0) AS s FROM invite_rebates WHERE inviter_id = ? AND status = 'granted'",
		uid); row != nil {
		rebateSum = floatOfAny(row["s"])
	}

	apiOK(w, map[string]any{
		"code":       code,
		"invited":    invited,
		"rebate_sum": rebateSum,
		// 规则文案由后端给出：前端只负责显示，避免前后端各写一份数字
		"rate_percent": s.App.InviteRatePercentPublic(),
		"max_rebates":  s.App.InviteMaxRebatesPublic(),
	})
}
