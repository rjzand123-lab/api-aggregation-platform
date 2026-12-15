// 登录日志落库（2026-12-15）：成功与失败都记，三列 IP 快照用于边缘节点判定失效时还原。
package app

import (
	"log"
)

// LoginLogEntry 一条登录尝试记录
type LoginLogEntry struct {
	UserID    int
	Username  string
	Kind      string
	Success   bool
	Reason    string
	IP        IPInfo
}

// RecordLoginLog 写入一条登录日志；失败只打日志，不影响登录结果。
func (a *App) RecordLoginLog(e LoginLogEntry) {
	if a == nil || a.DB == nil {
		return
	}
	if e.Kind == "" {
		e.Kind = "user"
	}
	success := 0
	if e.Success {
		success = 1
	}
	_, _, err := a.DB.Exec(
		`INSERT INTO login_logs (user_id, username, kind, success, reason, client_ip, client_ip_direct, client_ip_forwarded, ip_via, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?,NOW())`,
		e.UserID, TruncRunes(e.Username, 50), e.Kind, success, TruncRunes(e.Reason, 32),
		TruncRunes(IPNormalize(e.IP.Final), 45), TruncRunes(IPNormalize(e.IP.Direct), 45),
		TruncRunes(e.IP.Forwarded, 255), TruncRunes(e.IP.Via, 16))
	if err != nil {
		log.Printf("[login-log] 写入登录日志失败（不影响登录）user=%d kind=%s: %v", e.UserID, e.Kind, err)
	}
}