// 管理端请求日志查询支撑：筛选条件解析、总数统计、当前页明细、下拉选项。
//
// 从 adminlogs.go 拆出（原文件超 200 行、原 adminLogs 函数超 50 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// logFilter 解析日志筛选条件，返回 WHERE 与参数（维度构造见 admin-logs-filters.go 的 logCond*）；
// 空片段跳过：非法参数表现为该条件不生效，不 500、不退化成全表条件。
func (s *Server) logFilter(r *http.Request) (string, []any) {
	conds := []func(*http.Request) (string, []any){
		logCondModel, logCondStatus, logCondSourceKey, logCondSession, logCondTime,
		logCondStatusCode, logCondErrorSource, logCondProtocol,
		logCondStream, logCondAttempt, logCondDiag,
	}
	where := []string{"1=1"}
	args := []any{}
	for _, cond := range conds {
		if frag, a := cond(r); frag != "" {
			where = append(where, frag)
			args = append(args, a...)
		}
	}
	return strings.Join(where, " AND "), args
}

// logJoin 日志查询统一的数据来源与关联
//
// 关键词筛选会匹配 s.name（API 源名），所以「有 WHERE 的地方」都必须带上
// 这个关联。分开写会漏掉计数组的 JOIN，表现为筛选一出关键词就整页报
// 「查询失败」——而逐条明细却是好的，很难一眼看出。
const logJoin = ` FROM request_logs r
		 LEFT JOIN client_keys c ON c.id = r.client_key_id
		 LEFT JOIN api_sources s ON s.id = r.source_id`

// logCount 统计符合筛选条件的日志总数
func (s *Server) logCount(whereSQL string, args []any) int {
	total := 0
	if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c"+logJoin+" WHERE "+whereSQL, args...); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logDetailCols 明细查询的列清单（单点定义：逐条视图与合并视图第二步共用，防漏列）。
const logDetailCols = `r.id, r.client_key_id, r.source_id, r.source_key_note, r.model, r.stream,
		        r.status, r.status_code, r.response_ms, r.ttft_ms, r.prompt_tokens,
		        r.completion_tokens, r.cached_tokens, r.cost, r.finish_reason,
		        r.protocol_in, r.protocol_out, r.error_message, r.requested_at, r.created_at,
		        c.name AS client_name, s.name AS source_name,
		        r.upstream_model, r.messages_count, r.prompt_chars, r.prompt_chars_sent,
		        r.trim_applied, r.trimmed_messages_count, r.tools_count, r.tool_calls_count,
		        r.attempt_count, r.response_state, r.protocol_findings,
		        r.model_identity_changed, r.identity_change_reason, r.parameter_profile,
		        r.payload_path, r.recv_at, r.sent_at, r.resp_at, r.error_source,
		        r.client_ip, r.client_ip_direct, r.client_ip_forwarded,
		        r.session_fp, r.session_msg_count,
		        (r.request_body IS NOT NULL AND r.request_body <> '') AS has_inline_body,
		        (r.upstream_error IS NOT NULL AND r.upstream_error <> '') AS has_inline_err`

// logQueryRows 取当前页日志明细；出错返回 nil（调用方据此回 500）
func (s *Server) logQueryRows(whereSQL string, args []any, per, page int) []map[string]any {
	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(
		`SELECT `+logDetailCols+logJoin+`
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
