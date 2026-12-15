package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// recordLoginAttempt 记录一次登录尝试（成功/失败），IP 三列取自统一解析链。
func (s *Server) recordLoginAttempt(r *http.Request, kind string, uid int, username string, success bool, reason string) {
	if s == nil || s.App == nil {
		return
	}
	info := app.ResolveIPInfo(r.Header, r.RemoteAddr, s.App)
	s.App.RecordLoginLog(app.LoginLogEntry{
		UserID: uid, Username: username, Kind: kind,
		Success: success, Reason: reason, IP: info,
	})
}