// 按会话（绘画 ID）折叠分组；分页口径与 groupsql 一致（先对组分页再取明细）。
package httpsrv

import (
	"net/http"
	"strings"
)

// logSessionKeyExpr 会话分组的组键（直接引用列，不能包 COALESCE）
//
// session_fp 是 NOT NULL DEFAULT ''，无会话请求天然是空串；包一层函数会让
// 索引失效（实测 180ms → 3ms）。
const logSessionKeyExpr = "r.session_fp"

// logSessionEmptyCap 空会话组一次最多取回的明细条数。
//
// 3.1 万条升级前的老记录 session_fp 都是空串，会全落进同一个「无会话ID」组；
// 若按组取全部明细，一次要读 3 万行并渲染，页面直接卡死。
const logSessionEmptyCap = 200

// logSessionCount 符合条件的会话组数（分页总数）
//
// 不关联 client_keys / api_sources：筛选条件已不依赖它们（源名匹配改子查询），
// 关联会让 GROUP BY 放弃会话索引（3 万行实测 16ms → 173ms）。
func (s *Server) logSessionCount(whereSQL string, args []any) int {
	q := "SELECT COUNT(*) c FROM (SELECT 1 AS x FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + logSessionKeyExpr + ") t"
	total := 0
	if row, err := s.App.DB.QueryRow(q, args...); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logSessionKeys 取本页的会话键（按最近一次调用倒序）
//
// 只取键，不再顺带算聚合：旧版带 MIN/MAX/COUNT 会让排序退化成全索引扫描 + filesort。
// 依赖 idx_session_id (session_fp, id)：ORDER BY MAX(id) 走松散索引扫描。
func (s *Server) logSessionKeys(whereSQL string, args []any, per, page int) []map[string]any {
	q := "SELECT r.session_fp AS k1 FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + logSessionKeyExpr + " ORDER BY MAX(r.id) DESC LIMIT ? OFFSET ?"
	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(q, listArgs...)
	if err != nil {
		return nil
	}
	return rows
}

// logSessionSummaries 按本页会话键聚合摘要（不取明细，展开时再按需拉取）
func (s *Server) logSessionSummaries(whereSQL string, args []any, keys []map[string]any) []map[string]any {
	if len(keys) == 0 {
		return []map[string]any{}
	}
	nonEmpty := make([]string, 0, len(keys))
	tupleArgs := make([]any, 0, len(keys))
	hasEmpty := false
	for _, k := range keys {
		fp := strOf(k, "k1")
		if fp == "" {
			hasEmpty = true
			continue
		}
		nonEmpty = append(nonEmpty, "?")
		tupleArgs = append(tupleArgs, fp)
	}
	byKey := map[string]map[string]any{}
	if len(nonEmpty) > 0 {
		q := "SELECT r.session_fp AS k1, " + logSessionAggCols + logSourceJoin +
			" WHERE " + whereSQL + " AND " + logSessionKeyExpr + " IN (" + strings.Join(nonEmpty, ", ") + ")" +
			" GROUP BY " + logSessionKeyExpr
		rows, err := s.App.DB.Query(q, append(append([]any{}, args...), tupleArgs...)...)
		if err == nil {
			for _, row := range rows {
				byKey[strOf(row, "k1")] = row
			}
		}
	}
	if hasEmpty {
		q := "SELECT x.k1, COUNT(*) AS gn, MIN(x.created_at) AS gstart, MAX(x.created_at) AS gend," +
			" MAX(x.session_msg_count) AS gmsg," +
			" SUM(CASE WHEN x.status = 0 THEN 1 ELSE 0 END) AS gfail," +
			" SUM(CASE WHEN x.status = 1 THEN 1 ELSE 0 END) AS gok," +
			" SUM(CASE WHEN x.status = 2 THEN 1 ELSE 0 END) AS gpend," +
			" GROUP_CONCAT(DISTINCT x.model ORDER BY x.model SEPARATOR '\\n') AS gmodels," +
			" GROUP_CONCAT(DISTINCT s.name ORDER BY s.name SEPARATOR '\\n') AS gsources," +
			" MIN(COALESCE(x.recv_at, x.created_at)) AS gfirst," +
			" MAX(COALESCE(x.recv_at, x.created_at)) AS glast" +
			" FROM (SELECT r.session_fp AS k1, r.created_at, r.session_msg_count, r.status, r.model, r.recv_at, r.source_id" +
			" FROM request_logs r WHERE " + whereSQL + " AND " + logSessionKeyExpr + " = '' ORDER BY r.id DESC LIMIT ?) x" +
			" LEFT JOIN api_sources s ON s.id = x.source_id GROUP BY x.k1"
		rows, err := s.App.DB.Query(q, append(append([]any{}, args...), logSessionEmptyCap)...)
		if err == nil {
			for _, row := range rows {
				byKey[""] = row
			}
		}
	}
	groups := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		fp := strOf(k, "k1")
		row := byKey[fp]
		g := map[string]any{
			"session_fp": fp,
			"items":      []map[string]any{},
			"count":      intOfAny(row, "gn"),
			"ok":         intOfAny(row, "gok"),
			"fail":       intOfAny(row, "gfail"),
			"pending":    intOfAny(row, "gpend"),
			"msg_count":  intOfAny(row, "gmsg"),
			"models":     splitConcat(strOf(row, "gmodels")),
			"sources":    splitConcat(strOf(row, "gsources")),
			"first_at":   strOf(row, "gfirst"),
			"last_at":    strOf(row, "glast"),
		}
		if fp == "" {
			g["capped"] = logSessionEmptyCap
		}
		groups = append(groups, g)
	}
	return groups
}

// logSourceJoin 会话聚合只需要源名，不需要客户端名（少一次关联）
const logSourceJoin = ` FROM request_logs r
		 LEFT JOIN api_sources s ON s.id = r.source_id`

// logSessionAggCols 非空会话组的聚合列（与 logSessionSummaries 的读取键一致）
const logSessionAggCols = "COUNT(*) AS gn, MIN(r.created_at) AS gstart, MAX(r.created_at) AS gend," +
	" MAX(r.session_msg_count) AS gmsg," +
	" SUM(CASE WHEN r.status = 0 THEN 1 ELSE 0 END) AS gfail," +
	" SUM(CASE WHEN r.status = 1 THEN 1 ELSE 0 END) AS gok," +
	" SUM(CASE WHEN r.status = 2 THEN 1 ELSE 0 END) AS gpend," +
	" GROUP_CONCAT(DISTINCT r.model ORDER BY r.model SEPARATOR '\\n') AS gmodels," +
	" GROUP_CONCAT(DISTINCT s.name ORDER BY s.name SEPARATOR '\\n') AS gsources," +
	" MIN(COALESCE(r.recv_at, r.created_at)) AS gfirst," +
	" MAX(COALESCE(r.recv_at, r.created_at)) AS glast"

// splitConcat 把 GROUP_CONCAT 的结果拆成数组（空串返回空数组）
func splitConcat(raw string) []string {
	if raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// logSessionDetailRows 按会话键取明细（展开某段对话时调用；空会话组封顶）
func (s *Server) logSessionDetailRows(whereSQL string, args []any, fp string) []map[string]any {
	q := "SELECT " + logDetailCols + logJoin +
		" WHERE " + whereSQL + " AND " + logSessionKeyExpr + " = ? ORDER BY r.id DESC"
	qargs := append(append([]any{}, args...), fp)
	if fp == "" {
		q += " LIMIT ?"
		qargs = append(qargs, logSessionEmptyCap)
	}
	rows, err := s.App.DB.Query(q, qargs...)
	if err != nil {
		return nil
	}
	return rows
}

// adminLogSessionRows 展开某段会话时按需取明细（只读，沿用日志页筛选条件）
func (s *Server) adminLogSessionRows(w http.ResponseWriter, r *http.Request) {
	fp := strings.TrimSpace(r.URL.Query().Get("session"))
	if len(fp) > 32 {
		apiErr(w, "会话标识无效", 400)
		return
	}
	whereSQL, args := s.logFilter(r)
	rows := s.logSessionDetailRows(whereSQL, args, fp)
	if rows == nil {
		apiErr(w, "查询失败", 500)
		return
	}
	apiOK(w, map[string]any{"session_fp": fp, "items": logRowsToMaps(rows)})
}
