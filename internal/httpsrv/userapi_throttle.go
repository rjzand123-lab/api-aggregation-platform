// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// errBody 错误响应体（用户端形状，PHP api_err 输出 ok,error）
type errBody struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	// Debug 仅调试开启时出现，与 PHP api_err 保持兼容（PHP 不输出该字段）
	Debug map[string]any `json:"debug,omitempty"`
}

// apiOK 成功响应
func apiOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, okBody{OK: true, Data: data})
}

// apiErr 错误响应
// 详细决策记录已移入知识库与提交说明。
func apiErr(w http.ResponseWriter, msg string, code int) {
	// 5xx 才附调试信息：4xx 是客户端问题，堆栈对排查没有价值还泄露内部结构
	var dbg map[string]any
	if code >= 500 {
		// debugAdminOnly 为关时（单机自排查）保持旧行为；为开时仅管理端可见
		if !DebugAdminOnly() || isAdminWriter(w) {
			dbg = errDebug(msg)
		}
	}
	writeJSON(w, code, errBody{OK: false, Error: msg, Debug: dbg})
}

func appInt(m map[string]any, k string) int {
	return intOfAny(m, k)
}

func sessionID(r *http.Request, kind string) string {
	name := userCookieName
	if kind == "admin" {
		name = adminCookieName
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

// ---------------------------------------------------------------- 限速

// throttleWindowSec 默认限速窗口（15 分钟，与各处「请 15 分钟后再试」文案一致）
const throttleWindowSec int64 = 900

func (s *Server) throttleKey(action, subject string) string {
	return s.throttleKeyWin(action, subject, throttleWindowSec)
}

// throttleKeyWin 按指定窗口长度分桶的限速键（秒）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) throttleKeyWin(action, subject string, winSec int64) string {
	if winSec <= 0 {
		winSec = throttleWindowSec
	}
	w := strconv.FormatInt(time.Now().Unix()/winSec, 10)
	key := "thr:" + action + ":" + subject + ":" + w
	// rate_counters.ckey 是 varchar(50)：IPv6（45 字符）+ 长动作名会超长，
	// MySQL 静默截断后不同主体共用计数器（误锁/绕过）。超长时把主体压成
	// 定长摘要，键结构与其余调用方保持一致。
	if len(key) > 50 {
		key = "thr:" + action + ":" + shortHash(subject) + ":" + w
	}
	return key
}

// throttleMaxFails 单窗口内允许的失败次数上限（登录/签到/兑换/下单共用）
const throttleMaxFails = 5

// throttleLockedN 该主体（IP 或 uid）在当前窗口的计数是否已达阈值
//
// 三态判定见 throttleDeny；本函数只负责拼键。
func (s *Server) throttleLockedN(action, subject string, threshold int) bool {
	return s.throttleLockedWinN(action, subject, threshold, throttleWindowSec)
}

// throttleLockedWinN 同 throttleLockedN，但可指定窗口长度（秒）
//
// 用于「1 小时 N 条」这类窗口与默认 15 分钟不同的场景（工单创建）。
func (s *Server) throttleLockedWinN(action, subject string, threshold int, winSec int64) bool {
	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		s.throttleKeyWin(action, subject, winSec), "win")
	return throttleDeny(row, err, threshold, "action="+action)
}

// throttleDeny 限速计数的三态判定（用户端与管理员登录共用这一份，禁止各写一套）
// 详细决策记录已移入知识库与提交说明。
func throttleDeny(row map[string]any, err error, threshold int, tag string) bool {
	if errors.Is(err, mydb.ErrNoRows) {
		return false
	}
	if err != nil {
		log.Printf("[throttle] 查询限速计数失败，按已锁定处理 %s: %v", tag, err)
		return true
	}
	return intOfAny(row, "count") >= threshold
}

func (s *Server) throttleLocked(action, ip string) bool {
	return s.throttleLockedN(action, ip, throttleMaxFails)
}

func (s *Server) throttleFail(action, ip string) {
	s.App.ThrottleFail(s.throttleKey(action, ip))
}

// throttleHitWin 在指定窗口上记一次计数（不限失败，用于「每窗口最多 N 次」的动作）
func (s *Server) throttleHitWin(action, subject string, winSec int64) {
	s.App.ThrottleFail(s.throttleKeyWin(action, subject, winSec))
}

func (s *Server) throttleClear(action, ip string) {
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", s.throttleKey(action, ip))
}

// clientIP 限速/注册/签到/兑换用的客户端 IP —— **必须不可伪造**
// 详细决策记录已移入知识库与提交说明。
func clientIP(r *http.Request) string {
	s := errLoggerInstance.get()
	if s == nil || s.App == nil {
		return app.IPNormalize(r.RemoteAddr)
	}
	return app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)
}

var _ = json.Marshal
