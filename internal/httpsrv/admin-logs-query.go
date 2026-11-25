// 管理端请求日志查询支撑：筛选条件解析、总数统计、当前页明细、下拉选项。
//
// 从 adminlogs.go 拆出（原文件超 200 行、原 adminLogs 函数超 50 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// logFilter 解析日志筛选条件，返回 WHERE 子句与参数
//
// 参数与 PHP api/admin-routes/logs.php 对齐：支持 status/source/key/q。
// q 里的 % _ 按 ESCAPE '!' 转义，避免用户输入被当成通配符。
func (s *Server) logFilter(r *http.Request) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	// q：模型名模糊（PHP 用 ESCAPE '!' 处理 % _ 通配符）
	if v := strings.TrimSpace(r.URL.Query().Get("q")); v != "" {
		esc := strings.ReplaceAll(v, "!", "!!")
		esc = strings.ReplaceAll(esc, "%", "!%")
		esc = strings.ReplaceAll(esc, "_", "!_")
		where = append(where, "r.model LIKE ? ESCAPE '!'")
		args = append(args, "%"+esc+"%")
	}
	if v := strings.TrimSpace(r.URL.Query().Get("status")); v == "0" || v == "1" {
		where = append(where, "r.status = ?")
		args = append(args, app.AtoiSafe(v))
	}
	if v := app.AtoiSafe(r.URL.Query().Get("source")); v > 0 {
		where = append(where, "r.source_id = ?")
		args = append(args, v)
	}
	if v := app.AtoiSafe(r.URL.Query().Get("key")); v > 0 {
		where = append(where, "r.client_key_id = ?")
		args = append(args, v)
	}
	whereSQL := strings.Join(where, " AND ")
	return whereSQL, args
}

// logCount 统计符合筛选条件的日志总数
func (s *Server) logCount(whereSQL string, args []any) int {
	total := 0
	if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM request_logs r WHERE "+whereSQL, args...); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logQueryRows 取当前页日志明细；出错返回 nil（调用方据此回 500）
func (s *Server) logQueryRows(whereSQL string, args []any, per, page int) []map[string]any {
	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(
		`SELECT r.id, r.client_key_id, r.source_id, r.source_key_note, r.model, r.stream,
		        r.status, r.status_code, r.response_ms, r.ttft_ms, r.prompt_tokens,
		        r.completion_tokens, r.cached_tokens, r.cost, r.finish_reason,
		        r.protocol_in, r.protocol_out, r.error_message, r.requested_at, r.created_at,
		        c.name AS client_name, s.name AS source_name,
		        r.upstream_model, r.messages_count, r.prompt_chars_sent,
		        r.trim_applied, r.trimmed_messages_count, r.tools_count, r.tool_calls_count,
		        r.attempt_count, r.response_state, r.protocol_findings,
		        r.model_identity_changed, r.identity_change_reason, r.parameter_profile,
		        r.payload_path, r.recv_at, r.sent_at, r.resp_at, r.error_source,
		        (r.request_body IS NOT NULL AND r.request_body <> '') AS has_inline_body
		 FROM request_logs r
		 LEFT JOIN client_keys c ON c.id = r.client_key_id
		 LEFT JOIN api_sources s ON s.id = r.source_id
		 WHERE `+whereSQL+`
		 ORDER BY r.id DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil
	}
	return rows
}

// logFilterOptions 日志页的下拉筛选项（源列表与密钥列表）
func (s *Server) logFilterOptions() ([]map[string]any, []map[string]any) {
	srcOpts := []map[string]any{}
	if sr, err := s.App.DB.Query("SELECT id, name FROM api_sources ORDER BY priority ASC"); err == nil {
		for _, x := range sr {
			srcOpts = append(srcOpts, map[string]any{"id": appInt(x, "id"), "name": strOf(x, "name")})
		}
	}
	keyOpts := []map[string]any{}
	if kr, err := s.App.DB.Query("SELECT id, name FROM client_keys ORDER BY id ASC"); err == nil {
		for _, x := range kr {
			keyOpts = append(keyOpts, map[string]any{"id": appInt(x, "id"), "name": strOf(x, "name")})
		}
	}
	return srcOpts, keyOpts
}
