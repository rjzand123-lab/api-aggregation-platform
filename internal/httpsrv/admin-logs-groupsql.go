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
//
// ## 三组表达式必须严格区分（2026-12-09 上线即挂的教训）
//
// 同一个分组维度在三种场合写法不同，混用会产生**不报错但结果为空**的 SQL：
//
//	logWindowExprs  裸表达式    用在 WHERE (...) IN (...)：别名在那里非法
//	logWindowAliased 表达式 AS k1..k4  用在 SELECT / GROUP BY：列名必须是 k1..k4
//	（GROUP BY 用别名可以，用裸表达式也可以，这里统一用别名避免写两遍）
//
// 第一版把「裸表达式」当成了「带别名」，于是第一步取回的 k1..k4 全是空串，
// 第二步的四元组条件永远匹配不到行，页面显示「没有符合条件的记录」。
package httpsrv

import (
	"strings"

	"aiapigo/internal/app"
)

// logWindowExprs 分组维度的四个**裸**表达式（不带别名）
//
// 顺序与 Go 侧 logGroupByWindow 的键一致：日期、窗口序号、客户端、模型。
// 窗口序号用 DIV（整数除法）而不是 FLOOR(a/b)：后者在 MySQL 里先算成
// DECIMAL 再取整，而 DIV 直接得整数，与 Go 的 (ts-dayStart)/winSize 同义。
//
// winSize 来自 adminLogsList 的白名单（600/3600/86400），不是外部输入，
// 所以可以直接拼进 SQL；仍然不用 fmt 拼用户输入，避免以后被误改成动态值。
func logWindowExprs(winSize int64) [4]string {
	w := app.Itoa(int(winSize))
	return [4]string{
		"DATE(r.created_at)",
		"(TIMESTAMPDIFF(SECOND, DATE(r.created_at), r.created_at) DIV " + w + ")",
		"COALESCE(r.client_key_id, 0)",
		"COALESCE(r.model, '')",
	}
}

// logWindowAliased 四个维度带别名（k1..k4），供 SELECT / GROUP BY 使用
func logWindowAliased(winSize int64) string {
	exprs := logWindowExprs(winSize)
	parts := make([]string, 0, 4)
	for i, e := range exprs {
		parts = append(parts, e+" AS k"+app.Itoa(i+1))
	}
	return strings.Join(parts, ", ")
}

// logWindowTupleInner 裸表达式用逗号连接（供 GROUP BY 使用，不带括号）
//
// GROUP BY 要的是 "a, b, c, d"，而 IN 要的是 "(a, b, c, d)"。
// 两者只差一对括号，但写成同一个函数就必然有一处用错。
func logWindowTupleInner(winSize int64) string {
	exprs := logWindowExprs(winSize)
	return strings.Join(exprs[:], ", ")
}

// logWindowTuple 裸表达式拼成 (a, b, c, d)，供 IN 使用
func logWindowTuple(winSize int64) string {
	return "(" + logWindowTupleInner(winSize) + ")"
}

// logGroupCount 符合条件的组数（分页总数用这个，不是记录条数）
func (s *Server) logGroupCount(whereSQL string, winSize int64) int {
	// GROUP BY 用**裸表达式**而不是别名：MySQL 5.7 里
	// "GROUP BY expr AS k1" 是语法错误（别名只能单独出现，不能跟着 AS）。
	// 这一点在子查询里尤其隐蔽——整条语句直接 1064，接口只会回「查询失败」。
	q := "SELECT COUNT(*) c FROM (SELECT 1 AS x FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + logWindowTupleInner(winSize) + ") t"
	total := 0
	if row, err := s.App.DB.QueryRow(q); err == nil {
		total = intOfAny(row, "c")
	}
	return total
}

// logGroupKeys 取本页的组键（按最近一次记录倒序）
//
// 返回每组的四元键（k1..k4）+ 起止时间，供第二步取明细。排序用 MAX(r.id)：
// id 是自增主键，比 created_at 更能表达「谁更新」，且走主键不回表。
func (s *Server) logGroupKeys(whereSQL string, args []any, winSize int64, per, page int) []map[string]any {
	q := "SELECT " + logWindowAliased(winSize) +
		", MIN(r.created_at) AS gstart, MAX(r.created_at) AS gend, MAX(r.id) AS gid, COUNT(*) AS gn" +
		" FROM request_logs r WHERE " + whereSQL +
		" GROUP BY " + logWindowTupleInner(winSize) + " ORDER BY gid DESC LIMIT ? OFFSET ?"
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
//
// 注意 IN 里必须是**裸表达式**：SQL 标准不允许在 IN 的元组里写列别名，
// 写成 (expr AS k1, ...) IN (...) 是语法错误。
func (s *Server) logRowsOfGroups(whereSQL string, args []any, winSize int64, keys []map[string]any) []map[string]any {
	if len(keys) == 0 {
		return []map[string]any{}
	}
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
		" WHERE " + whereSQL + " AND " + logWindowTuple(winSize) + " IN (" + strings.Join(holders, ", ") + ")" +
		" ORDER BY r.id DESC"
	rows, err := s.App.DB.Query(q, append(append([]any{}, args...), tupleArgs...)...)
	if err != nil {
		return nil
	}
	return rows
}
