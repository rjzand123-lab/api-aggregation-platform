// 管理端 WorkBuddy 一键续期接口：只返回账号状态，不返回任何凭据。
package httpsrv

import "net/http"

func (s *Server) adminRelayRefreshAll(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	if sid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	data, ok := s.App.RefreshAllWorkBuddy(sid)
	if !ok {
		apiErr(w, "源不存在", 400)
		return
	}
	if e, _ := data["error"].(string); e != "" {
		apiErr(w, e, 400)
		return
	}
	apiOK(w, data)
}
