// 管理端：签到惩罚记录查询与手动解除。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

func adminCheckinPenaltyHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "checkin_penalties":
		limit := app.AtoiSafe(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 500 {
			limit = 200
		}
		apiOK(w, map[string]any{"list": s.App.CheckinPenaltyList(limit)})

	case "checkin_penalty_lift":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		uid := appInt(body, "user_id")
		if uid <= 0 {
			apiErr(w, "缺少用户编号", 400)
			return
		}
		if !s.App.CheckinPenaltyLift(uid, sess.Name) {
			apiErr(w, "该用户当前没有生效的签到限制", 400)
			return
		}
		apiOK(w, map[string]any{})
	}
}
