// 请求日志行的写入：INSERT（无占位行）与 UPDATE（补齐占位行）两条路径（2026-12-16）。
//
// 列名顺序来自 logging_rowvals.go 的 logRowCols，本文件只把那份清单拼成 SQL，
// 不重复列清单——加列时只改一处，两条路径同时生效。
package app

import "strings"

// logInsertSQL 由列清单生成 INSERT（占位符个数与列数由同一份清单决定，不可能错位）
func logInsertSQL(withRequestID bool) string {
	cols := logRowColsFor(withRequestID)
	ph := make([]string, len(cols))
	for i := range ph {
		ph[i] = "?"
	}
	return "INSERT INTO request_logs (`" + strings.Join(cols, "`, `") +
		"`) VALUES (" + strings.Join(ph, ",") + ")"
}

// logUpdateSQL 由列清单生成 UPDATE ... WHERE id = ?
//
// 刻意回填全部列而不是只更新「变了的那几列」：占位行只有少数列有值，
// 其余是默认值；只更新部分列时漏掉的那些会永远停在默认值，
// 表现为「某些字段在日志里始终为空」而且不报错。
func logUpdateSQL(withRequestID bool) string {
	cols := logRowColsFor(withRequestID)
	set := make([]string, len(cols))
	for i, c := range cols {
		set[i] = "`" + c + "` = ?"
	}
	return "UPDATE request_logs SET " + strings.Join(set, ", ") + " WHERE id = ?"
}

// insertLogRow 新插一行，返回新行 id
func (a *App) insertLogRow(vals []any, withRequestID bool) (int64, error) {
	_, id, err := a.DB.Exec(logInsertSQL(withRequestID), vals...)
	return id, err
}

// updateLogRow 用占位行 id 回填整行，返回该 id
//
// 追加 id 作为最后一个参数，与 logUpdateSQL 的 WHERE id = ? 对应。
func (a *App) updateLogRow(id int64, vals []any, withRequestID bool) (int64, error) {
	args := append(append([]any{}, vals...), id)
	if _, _, err := a.DB.Exec(logUpdateSQL(withRequestID), args...); err != nil {
		return 0, err
	}
	return id, nil
}
