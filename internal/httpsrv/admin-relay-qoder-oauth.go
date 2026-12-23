// Qoder 网页授权路由（2026-12-23）：begin 生成链接，poll 轮询授权结果。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminRelayQoderOAuth qoder_oauth_begin / qoder_oauth_poll
func (s *Server) adminRelayQoderOAuth(w http.ResponseWriter, r *http.Request, route string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	if route == "qoder_oauth_begin" {
		region := app.NormalizeQoderRegion(strOf(body, "region"))
		url, state, err := s.App.QoderOAuthBegin(region)
		if err != nil {
			apiErr(w, err.Error(), 400)
			return
		}
		apiOK(w, map[string]any{"url": url, "state": state, "expires_in": 600})
		return
	}
	cred, pending, msg := s.App.QoderOAuthPoll(strings.TrimSpace(strOf(body, "state")))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if pending || cred == nil {
		apiOK(w, map[string]any{"pending": true})
		return
	}
	apiOK(w, map[string]any{
		"pending":       false,
		"credential":    app.QoderSerializeCredential(cred),
		"uid":           cred.UID,
		"expires_at_ms": cred.ExpiresAtMs,
		"has_refresh":   cred.RefreshToken != "",
		"message":       "Qoder 网页授权成功，请粘贴到「密钥」框保存",
	})
}
