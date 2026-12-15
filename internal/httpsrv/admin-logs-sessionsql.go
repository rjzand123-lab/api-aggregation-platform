// 按会话（绘画 ID）折叠分组；分页口径与 groupsql 一致（先对组分页再取明细）。
package httpsrv

import (
	"strings"
)

// logSessionKeyExpr 会话分组的组键表达式（裸表达式，供 GROUP BY / IN 使用）
//
// COALESCE 到空串：session_fp 是 NOT NULL DEFAULT ''，没有会话的请求（探测、
// 无 messages）会全部落进「未识别会话」这一组，而不是变成 NULL 分成多组。
const logSessionKeyExpr = "COALESCE(r.session_fp, '')"

// logSessionCount 符合条件的会话组数（分页总数）
func (s *Server) logSessionCount(whereSQL string) int {
	q := "SELECT COUNT(*) c FROM (SELECT 1 AS x" + logJoin + " WHERE " + whereSQL +
		" GROUP BY " + logSessionKeyExpr + ") t"
	total := 0
	if row, err := s.App.DB.QueryRow(q); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logSessionKeys 取本页的会话键（按最近一次调用倒序）
func (s *Server) logSessionKeys(whereSQL string, args []any, per, page int) []map[string]any {
	q := "SELECT " + logSessionKeyExpr + " AS k1," +
		" MIN(r.created_at) AS gstart, MAX(r.created_at) AS gend, MAX(r.id) AS gid, COUNT(*) AS gn" +
		logJoin + " WHERE " + whereSQL +
		" GROUP BY " + logSessionKeyExpr + " ORDER BY gid DESC LIMIT ? OFFSET ?"
	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(q, listArgs...)
	if err != nil {
		return nil
	}
	return rows
}

// logRowsOfSessions 按本页会话键取明细
func (s *Server) logRowsOfSessions(whereSQL string, args []any, keys []map[string]any) []map[string]any {
	if len(keys) == 0 {
		return []map[string]any{}
	}
	holders := make([]string, 0, len(keys))
	tupleArgs := make([]any, 0, len(keys))
	for _, k := range keys {
		holders = append(holders, "?")
		tupleArgs = append(tupleArgs, strOf(k, "k1"))
	}
	q := "SELECT " + logDetailCols + logJoin +
		" WHERE " + whereSQL + " AND " + logSessionKeyExpr + " IN (" + strings.Join(holders, ", ") + ")" +
		" ORDER BY r.id DESC"
	rows, err := s.App.DB.Query(q, append(append([]any{}, args...), tupleArgs...)...)
	if err != nil {
		return nil
	}
	return rows
}
