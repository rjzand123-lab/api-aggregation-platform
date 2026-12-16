// 用户端请求日志：只看自己的。
//
// 为什么需要它（2026-11-28 需求）：
//
//	会话粘性/密钥绑定出问题时，管理员能翻后台日志，**用户看不到自己
//	的请求落在哪个源/哪把密钥上**，只能反馈「好像一直在换账号」这种
//	模糊描述，排查全靠猜。把已有数据开放给用户自查，是最快的定位方式。
//
// 安全边界（这是本文件最重要的部分）：
//
//	必须按 client_keys.user_id 严格隔离，绝不能复用管理端的 logFilter——
//	那里没有任何用户维度条件，直接用等于把全站日志暴露给任意登录用户。
//	所以这里**自己拼 WHERE**，并且只接受「属于当前用户」的密钥 id。
//
//	额外的硬约束：用户筛选参数里的 key 必须属于自己。若直接拼进 SQL，
//	用户传别人的 key_id 就能看到别人的日志——所以先查自己的密钥集合，
//	参数不在集合里就忽略该条件（表现为「筛选不生效」而非报错，
//	不泄露「这个 key 是否存在」）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userLogs 用户端请求日志（只含自己密钥产生的记录）
func (s *Server) userLogs(w http.ResponseWriter, r *http.Request, sess *session) {
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	const per = 30

	// 先取当前用户的全部密钥 id —— 既用于隔离，也用于校验筛选参数
	ownKeys := s.userOwnKeyIDs(sess.UID)
	if len(ownKeys) == 0 {
		// 没有密钥 = 没有请求，直接返回空页（不要退化成全表查询）
		apiOK(w, map[string]any{
			"list": []any{}, "total": 0, "page": page, "pages": 1, "per": per,
		})
		return
	}

	where, args := s.userLogWhere(r, ownKeys)
	total := 0
	if row, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM request_logs r WHERE "+where, args...); err == nil {
		total = intOfAny(row, "c")
	}

	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(
		`SELECT r.id, r.client_key_id, r.model, r.stream,
		        r.status, r.status_code, r.response_ms, r.ttft_ms,
		        r.prompt_tokens, r.completion_tokens, r.cached_tokens, r.cost, r.finish_reason,
		        r.error_message, r.created_at, r.requested_at, r.recv_at, r.messages_count,
		        r.client_ip, r.client_ip_direct, r.client_ip_forwarded,
		        (r.payload_path IS NOT NULL AND r.payload_path <> '')
		          OR (r.request_body IS NOT NULL AND r.request_body <> '') AS has_payload,
		        c.name AS client_name
		   FROM request_logs r
		   LEFT JOIN client_keys c ON c.id = r.client_key_id
		  WHERE `+where+`
		  ORDER BY r.id DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}

	pages := (total + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	apiOK(w, map[string]any{
		"list":  userLogRows(rows),
		"total": total,
		"page":  page,
		"pages": pages,
		"per":   per,
		// 金额（余额/消费）不在本接口下发：钱包页是唯一入口，见 user/wallet.html。
		// 曾经在这里加过顶部金额条，2026-11-28 按需求移除——日志页只负责
		// 「这一次请求发生了什么」，金额归钱包。
	})
}

// userLogWhere 构造「只能看自己」的 WHERE 子句
//
// 第一段（client_key_id IN (...)）是不可绕过的隔离条件，由调用方保证
// ownKeys 非空且确实属于该用户。后续筛选都是在这个前提下收窄。
func (s *Server) userLogWhere(r *http.Request, ownKeys []int) (string, []any) {
	q := r.URL.Query()
	// 隔离条件：只查自己密钥的记录
	ph := make([]string, len(ownKeys))
	args := make([]any, 0, len(ownKeys)+4)
	for i, id := range ownKeys {
		ph[i] = "?"
		args = append(args, id)
	}
	where := []string{"r.client_key_id IN (" + strings.Join(ph, ",") + ")"}

	// 按自己的某把密钥筛选（必须校验归属，否则能看别人的）
	if kid := app.AtoiSafe(q.Get("key")); kid > 0 && containsInt(ownKeys, kid) {
		where = append(where, "r.client_key_id = ?")
		args = append(args, kid)
	}
	// 按模型筛选
	if m := strings.TrimSpace(q.Get("model")); m != "" {
		where = append(where, "r.model = ?")
		args = append(args, m)
	}
	// 按状态筛选（success/error/pending）
	//
	// 失败判据写 status = 0 而不是 status <> 1：进行中（status=2）既不是成功
	// 也不是失败，用「不等于成功」当失败会让正在跑的请求混进失败列表。
	switch strings.TrimSpace(q.Get("status")) {
	case "success":
		where = append(where, "r.status = 1")
	case "error":
		where = append(where, "r.status = 0")
	case "pending":
		where = append(where, "r.status = 2")
	}
	// 只看出问题的请求（排查粘性/失败时最常用）
	if q.Get("only_error") == "1" {
		where = append(where, "r.status = 0")
	}
	return strings.Join(where, " AND "), args
}

// userOwnKeyIDs 当前用户名下的密钥 id 列表
func (s *Server) userOwnKeyIDs(userID int) []int {
	if userID <= 0 {
		return nil
	}
	rows, err := s.App.DB.Query(
		"SELECT id FROM client_keys WHERE user_id = ? ORDER BY id", userID)
	if err != nil {
		return nil
	}
	out := make([]int, 0, len(rows))
	for _, row := range rows {
		if id := intOfAny(row, "id"); id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// containsInt 判断切片是否含某值（筛选参数归属校验用）
func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
