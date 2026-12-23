// 用户端「查看请求载荷」：只能打开自己的日志，绝不复用 adminLogPayload。
// 日志 id 必须先经「属于自己」校验（client_keys.user_id 口径）再读载荷；
// 不存在/不属于自己统一 404，不泄露记录是否存在。
// 先校验后读盘（PayloadDetail 可能读入数 MB）；用户端不下发上游错误体。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userLogPayload 用户端查看单条日志载荷
func (s *Server) userLogPayload(w http.ResponseWriter, r *http.Request, sess *session) {
	logID := app.AtoiSafe(strings.TrimSpace(r.URL.Query().Get("id")))
	if logID <= 0 {
		apiErr(w, "参数错误：缺少日志 id", 400)
		return
	}
	if !s.userOwnsLog(sess.UID, logID) {
		// 与「日志已被清理」用同一句：不区分「不存在」与「不是你的」
		apiErr(w, "记录不存在或无权查看", 404)
		return
	}

	// 归属已确认，此处 App 必然可用（userOwnsLog 已判过），无需重复判空
	reqBody, upErr, path := s.App.PayloadDetail(int64(logID))
	_ = upErr // 用户端不下发上游错误体：只在管理员端可见
	if reqBody == "" && path == "" {
		apiErr(w, "该记录没有载荷（请求体未记录或已被清理）", 404)
		return
	}

	apiOK(w, map[string]any{
		"request_body": reqBody,
		"source":       payloadSource(reqBody, "", path),
	})
}

// userOwnsLog 这条日志是否属于该用户（水平越权校验的唯一入口）
//
// 用 EXISTS 子查询而不是「先查 ownKeys 再比对」：单条判断不需要把用户
// 全部密钥拉回来，而且 SQL 里就完成了归属联结，不会出现「中间集合被
// 篡改」的想象空间。参数全部绑定，不做字符串拼接。
func (s *Server) userOwnsLog(userID, logID int) bool {
	// App/DB 缺失（未安装完成、或单测里裸 Server）时一律拒绝：
	// 这里必须 fail closed——「查不了归属」不等于「可以看」。
	if s == nil || s.App == nil || s.App.DB == nil {
		return false
	}
	if userID <= 0 || logID <= 0 {
		return false
	}
	row, err := s.App.DB.QueryRow(
		`SELECT COUNT(*) c
		   FROM request_logs r
		   JOIN client_keys c ON c.id = r.client_key_id
		  WHERE r.id = ? AND c.user_id = ?`, logID, userID)
	if err != nil || row == nil {
		// 查询失败按「无权」处理：宁可看不了，也不能因为库抖动放行
		return false
	}
	return intOfAny(row, "c") > 0
}
