// 按会话（绘画 ID）折叠分组；分页口径与 groupsql 一致（先对组分页再取明细）。
package httpsrv

import (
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
func (s *Server) logSessionCount(whereSQL string) int {
	q := "SELECT COUNT(*) c FROM (SELECT 1 AS x FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + logSessionKeyExpr + ") t"
	total := 0
	if row, err := s.App.DB.QueryRow(q); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logSessionKeys 取本页的会话键（按最近一次调用倒序）
//
// 依赖 idx_session_id (session_fp, id)：ORDER BY MAX(id) 走松散索引扫描，
// 实测 4ms；没有这个索引时同一条查询要 138ms（全表扫 + 临时排序）。
func (s *Server) logSessionKeys(whereSQL string, args []any, per, page int) []map[string]any {
	q := "SELECT r.session_fp AS k1, MIN(r.created_at) AS gstart, MAX(r.created_at) AS gend," +
		" MAX(r.id) AS gid, COUNT(*) AS gn FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + logSessionKeyExpr + " ORDER BY gid DESC LIMIT ? OFFSET ?"
	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(q, listArgs...)
	if err != nil {
		return nil
	}
	return rows
}

// logRowsOfSessions 按本页会话键取明细（这里需要源名/客户端名，故带上关联）
//
// 空会话组单独封顶：它是「所有没会话标识的老记录」的集合，量大且不属于同一段
// 对话，取全部没有意义。其它会话按组全取（一段对话通常几十到几百条）。
func (s *Server) logRowsOfSessions(whereSQL string, args []any, keys []map[string]any) []map[string]any {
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
	var out []map[string]any
	if len(nonEmpty) > 0 {
		q := "SELECT " + logDetailCols + logJoin +
			" WHERE " + whereSQL + " AND " + logSessionKeyExpr + " IN (" + strings.Join(nonEmpty, ", ") + ")" +
			" ORDER BY r.id DESC"
		rows, err := s.App.DB.Query(q, append(append([]any{}, args...), tupleArgs...)...)
		if err != nil {
			return nil
		}
		out = rows
	}
	if hasEmpty {
		q := "SELECT " + logDetailCols + logJoin +
			" WHERE " + whereSQL + " AND " + logSessionKeyExpr + " = ''" +
			" ORDER BY r.id DESC LIMIT ?"
		rows, err := s.App.DB.Query(q, append(append([]any{}, args...), logSessionEmptyCap)...)
		if err != nil {
			return nil
		}
		out = append(out, rows...)
	}
	return out
}
