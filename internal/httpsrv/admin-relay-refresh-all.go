// 管理端一键续期接口（WorkBuddy / Trae）：只返回账号状态，不返回任何凭据。
package httpsrv

import "net/http"

func (s *Server) adminRelayRefreshAll(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	if sid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 按协议分派：两个渠道的续期协议完全不同，但对外契约（items/ok_count）
	// 一致，前端只需认一种形状。
	var data map[string]any
	var ok bool
	if src := s.App.SourceByID(sid); src != nil && strOf(src, "protocol") == "trae" {
		data, ok = s.App.RefreshAllTrae(sid)
	} else {
		data, ok = s.App.RefreshAllWorkBuddy(sid)
	}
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
