// 用户端「查看请求载荷」：只能打开自己的日志。
//
// 为什么需要（2026-11-28 需求）：用户端日志页加了「操作」列，要能看到自己
// 某次对话实际发往上游的请求体。管理端已有 adminLogPayload，但**绝不能**
// 直接复用——它按 id 直查，没有任何归属校验，任何登录用户传别人的
// log_id 就能读到别人的完整对话内容（典型的水平越权）。
//
// 安全边界（本文件唯一重要的事）：
//
//	日志 id 必须先经「属于自己」校验，通过后才去读载荷。校验用与列表
//	完全相同的口径——request_logs.client_key_id 必须落在
//	client_keys.user_id = 当前用户 的集合里。不存在/不属于自己统一返回
//	同一句 404，不泄露「这条日志是否存在」。
//
//	为什么不在读完之后再判：PayloadDetail 会把整段请求体（可能数 MB）读进
//	内存，先读后判等于让任何人都能用随机 id 逼服务端读盘，既是越权隐患也
//	是放大攻击面。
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
	if reqBody == "" && upErr == "" && path == "" {
		apiErr(w, "该记录没有载荷（请求体未记录或已被清理）", 404)
		return
	}

	apiOK(w, map[string]any{
		"request_body":   reqBody,
		"upstream_error": upErr,
		"source":         payloadSource(reqBody, upErr, path),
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
