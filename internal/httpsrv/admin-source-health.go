// 管理端渠道检查接口：只读诊断源级与账号级冷却状态。
package httpsrv

import (
	"net/http"
	"strconv"
)

// adminSourceHealth 渠道检查（只读）
func (s *Server) adminSourceHealth(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	if sid <= 0 {
		// 只读路由允许 GET：参数也可以从 query 取（后台「检查」按钮用 GET）。
		if v := r.URL.Query().Get("id"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				sid = n
			}
		}
	}
	if sid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	data, ok := s.App.SourceHealth(sid)
	if !ok {
		apiErr(w, "源不存在", 400)
		return
	}
	apiOK(w, data)
}
