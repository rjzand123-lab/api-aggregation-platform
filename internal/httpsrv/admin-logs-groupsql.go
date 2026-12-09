// 管理端请求日志：合并模式下的「按组分页」。
//
// ## 这个文件解决什么
//
// 2026-12-09 需求原话：「如果给它改成每小时或者每天之类的，它每页只会显示
// 那么一条。要不停的去翻译（翻页）」。
//
// 根因不是渲染，是分页位置错了：旧实现先按「原始条数」取 30 行
// （logQueryRows 的 LIMIT 30），再在 Go 里把这 30 行合并成组。于是选「每天」
// 时，30 条记录通常落在同一天同一模型下 → 合并成 1 组 → 每页只有一行。
// 而且 total/pages 用的是记录条数，不是组数，页码与内容对不上。
//
// 现在：**先在库里分组、对组做 LIMIT/OFFSET，再按本页的组取回明细**。
// 每页固定 30 组，页码与内容一致。
//
// ## 为什么不把明细也塞进一条 SQL
//
// MySQL 5.7 没有窗口函数，一条 SQL 里既分页组、又取组内全部明细，
// 只能靠 GROUP_CONCAT 拼 JSON，而明细行有 30 多个字段、含中文错误信息，
// 拼出来既可能被 group_concat_max_len 截断，也没法复用 logRowToMap。
// 分两步：第一步只取「本页有哪些组」（轻），第二步按组键取明细（走索引）。
package httpsrv

import (
	"strings"

	"aiapigo/internal/app"
)

// logWindowCols 分组维度：日期 + 窗口序号 + 客户端 + 模型
//
// 与前端文案「同客户端 + 同模型 + 同一窗口归为一行」逐字对应。
// 窗口序号用「当天 00:00 起的秒数 ÷ 窗口长度」算，与 logGroupByWindow
// 的 Go 实现同一口径——两处口径必须一致，否则「分组 SQL 说有 5 组、
// Go 重组出 7 组」，页码又会对不上。
//
// winSize 来自 adminLogsList 的白名单（600/3600/86400），不是外部输入，
// 所以可以直接拼进 SQL；仍然不用 fmt 拼用户输入，避免以后被误改成动态值。
func logWindowCols(winSize int64) string {
	return "DATE(r.created_at), FLOOR(TIMESTAMPDIFF(SECOND, DATE(r.created_at), r.created_at) / " +
		app.Itoa(int(winSize)) + "), COALESCE(r.client_key_id, 0), COALESCE(r.model, '')"
}

// logGroupCount 符合条件的组数（分页总数用这个，不是记录条数）
func (s *Server) logGroupCount(whereSQL string, winSize int64) int {
	cols := logWindowCols(winSize)
	q := "SELECT COUNT(*) c FROM (SELECT 1 FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + cols + ") t"
	total := 0
	if row, err := s.App.DB.QueryRow(q); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logGroupKeys 取本页的组键（按最近一次记录倒序）
//
// 返回每组的四元键 + 起止时间，供第二步取明细。排序用 MAX(r.id)：
// id 是自增主键，比 created_at 更能表达「谁更新」，且走主键不回表。
func (s *Server) logGroupKeys(whereSQL string, args []any, winSize int64, per, page int) []map[string]any {
	cols := logWindowCols(winSize)
	q := "SELECT " + cols + " AS k1, " +
		" MIN(r.created_at) AS gstart, MAX(r.created_at) AS gend, MAX(r.id) AS gid, COUNT(*) AS gn" +
		" FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + cols + " ORDER BY gid DESC LIMIT ? OFFSET ?"
	listArgs := append(append([]any{}, args...), per, (page-1)*per)
	rows, err := s.App.DB.Query(q, listArgs...)
	if err != nil {
		return nil
	}
	return rows
}

// logRowsOfGroups 取回本页这些组的明细行
//
// 用四元组 IN 精确命中，不用「时间范围」近似：同一时刻可能既有 A 模型的
// 记录也有 B 模型的，用范围会把别组的行拉进来，导致组内条数变多。
func (s *Server) logRowsOfGroups(whereSQL string, args []any, winSize int64, keys []map[string]any) []map[string]any {
	if len(keys) == 0 {
		return []map[string]any{}
	}
	cols := logWindowCols(winSize)
	holders := make([]string, 0, len(keys))
	tupleArgs := make([]any, 0, len(keys)*4)
	for _, k := range keys {
		holders = append(holders, "(?, ?, ?, ?)")
		tupleArgs = append(tupleArgs,
			strOf(k, "k1"), intOfAny(k, "k2"), intOfAny(k, "k3"), strOf(k, "k4"))
	}
	// 明细列与 logQueryRows 完全一致：两处各写一份 SELECT 列表，
	// 迟早会在「新增一列忘了同步」上分叉，所以这里复用同一段 SQL 常量。
	q := "SELECT " + logDetailCols + " FROM request_logs r" +
		" LEFT JOIN client_keys c ON c.id = r.client_key_id" +
		" LEFT JOIN api_sources s ON s.id = r.source_id" +
		" WHERE " + whereSQL + " AND (" + cols + ") IN (" + strings.Join(holders, ", ") + ")" +
		" ORDER BY r.id DESC"
	rows, err := s.App.DB.Query(q, append(append([]any{}, args...), tupleArgs...)...)
	if err != nil {
		return nil
	}
	return rows
}
