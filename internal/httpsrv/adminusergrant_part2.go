// 本文件由 adminusergrant.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
)

// grantReset 清零已用量（保留档位与总量）
func (s *Server) grantReset(w http.ResponseWriter, r *http.Request) {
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
	if s.App.UserGrant(uid) == nil {
		apiErr(w, "该用户没有额外额度", 404)
		return
	}
	if err := s.App.GrantResetUsed(uid); err != nil {
		apiErr(w, "清零失败", 500)
		return
	}
	apiOK(w, map[string]any{"grant": s.grantView(uid, s.App.UserGrant(uid))})
}

// grantDel 彻底收回额外额度
func (s *Server) grantDel(w http.ResponseWriter, r *http.Request) {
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
	if err := s.App.GrantDelete(uid); err != nil {
		apiErr(w, "收回失败", 500)
		return
	}
	apiOK(w, map[string]any{})
}
