// 从 SQL 字符串里提取表名（表访问频率统计用，见 tablestats.go）。
//
// ## 为什么不用一条大正则
//
// 这是**每次** Query/Exec 都走的路径，正则的编译与回溯开销在这里不可接受，
// 而且正则很难同时正确处理注释、字符串字面量（WHERE x = 'from y'）与
// 反引号标识符。所以这里是一次 O(n) 的字节扫描：
//
//  1. 逐字节走，遇到字符串/反引号/注释整段跳过（避免把 'from' 当关键字）
//  2. 只认 8 个引入词：FROM / JOIN（读）、INTO / UPDATE / INSERT / REPLACE /
//     DELETE（写）
//  3. 引入词之后读一个「可能是表名」的标识符，落在停用词表里就跳过
//
// 拿不到就返回空，**绝不报错**——统计是旁路，不许影响主流程。
//
// ## 性能约束
//
// 关键字匹配不调 strings.EqualFold（它带 Unicode 折叠逻辑），也不调
// strings.ToLower（会为大小写混合的标识符分配内存）：这里只做 ASCII 折叠的
// 逐字节比较，去重缓冲是栈上的定长数组，热路径零分配。
//
// ## 已知取舍
//
//   - 子查询、派生表都会被抓到（FROM 后面跟 ( 时本段放弃，内层 FROM 仍会被扫到）
//   - db.tbl 取最后一段；反引号里的名字原样保留（Linux 下 MySQL 表名区分大小写）
//   - 语句超过 maxSQLScan 字节只扫前 maxSQLScan：超长 SQL 通常是大 IN 列表，
//     表名都在开头，截断不影响正确性
package app

const (
	// maxTablesPerSQL 单条语句最多记几张表：再多基本是异常拼接，记了也没用
	maxTablesPerSQL = 8
	// maxSQLScan 扫描上限（字节）。见文件头「已知取舍」
	maxSQLScan = 4096
)

// 关键字编号
const (
	kwNone = iota
	kwFrom
	kwJoin
	kwInto
	kwUpdate
	kwSelect
	kwInsert
	kwDelete
	kwReplace
)

// tableSink 接收提取结果的去处。用接口而不是闭包：
// 闭包捕获接收者会在每次查询时分配一次（实测 32B/2allocs），接口值不会。
type tableSink interface {
	hit(name string, write bool)
}

// tableScanner 一次提取的扫描状态。全部字段在栈上，不分配。
type tableScanner struct {
	sql    string
	sink   tableSink
	depth  int  // 括号深度：>0 表示在子查询里，里面的 FROM 是读
	write  bool // 语句动词方向（UPDATE/INSERT/DELETE = 写）
	verbOK bool // 语句动词是否已确定
	seen   tableWalk
}

// forEachTable 扫描 SQL，把每张（去重后的）表交给 sink，返回上报的张数。
//
// writeHint 来自调用点（Exec = true，Query = false），仅在语句动词认不出时兜底。
// 这是唯一的提取入口：不返回切片，避免每次查询都为结果分配内存。
func forEachTable(sql string, writeHint bool, sink tableSink) int {
	if len(sql) > maxSQLScan {
		sql = sql[:maxSQLScan]
	}
	s := &tableScanner{sql: sql, sink: sink, write: writeHint}
	for i := 0; i < len(s.sql); {
		i = s.step(i)
	}
	return s.seen.n
}

// step 处理一个字节（或一段可整体跳过的结构），返回下一个位置
func (s *tableScanner) step(i int) int {
	c := s.sql[i]
	n := len(s.sql)
	switch {
	case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		return i + 1
	case c == '\'' || c == '"' || c == '\x60':
		return skipSQLQuoted(s.sql, i)
	case c == '#':
		return skipSQLLine(s.sql, i)
	case c == '-':
		if i+1 < n && s.sql[i+1] == '-' {
			return skipSQLLine(s.sql, i)
		}
	case c == '/':
		if i+1 < n && s.sql[i+1] == '*' {
			return skipSQLBlock(s.sql, i)
		}
	case c == '(':
		s.depth++
		return i + 1
	case c == ')':
		if s.depth > 0 {
			s.depth--
		}
		return i + 1
	case isSQLIdentStart(c):
		start := i
		for i < n && isSQLIdentChar(s.sql[i]) {
			i++
		}
		s.word(start, i)
		return i
	}
	return i + 1
}

// word 处理一个标识符 sql[start:end]
func (s *tableScanner) word(start, end int) {
	switch kwOf(s.sql[start:end]) {
	case kwSelect:
		if !s.verbOK {
			s.write, s.verbOK = false, true
		}
	case kwInsert, kwReplace, kwDelete:
		if !s.verbOK {
			s.write, s.verbOK = true, true
		}
	case kwUpdate:
		// 语句动词位的 UPDATE 后面就是表名；ON DUPLICATE KEY UPDATE 里的
		// UPDATE 不算（那时 verbOK 已为 true）。
		if !s.verbOK {
			s.write, s.verbOK = true, true
			s.table(end, true)
		}
	case kwInto:
		s.table(end, true)
	case kwFrom, kwJoin:
		// 写语句的主表（DELETE FROM t）算写；子查询里的 FROM 一律算读。
		s.table(end, s.write && s.depth == 0)
	}
}

// table 从 i 读一个表名并上报
func (s *tableScanner) table(i int, write bool) {
	name := readTableName(s.sql, i)
	if name == "" {
		return
	}
	s.seen.emit(name, write, s.sink)
}

// readTableName 从 i 开始读一个表名；不是表名返回空串。
//
// 支持反引号、db.tbl 限定名，以及 FROM 与表名之间的修饰词（IGNORE / LOW_PRIORITY…）。
func readTableName(s string, i int) string {
	name := ""
	for {
		i = skipSQLSpace(s, i)
		if i >= len(s) {
			break
		}
		c := s[i]
		switch {
		case c == '\x60': // 反引号标识符
			end := skipSQLQuoted(s, i)
			part := s[i+1 : end-1]
			if part == "" {
				return ""
			}
			name = part
			i = end
		case isSQLIdentStart(c):
			start := i
			for i < len(s) && isSQLIdentChar(s[i]) {
				i++
			}
			w := s[start:i]
			if name == "" && kwStopOf(w) {
				continue // 修饰词，继续往后找真正的表名
			}
			name = w // 裸标识符保持原样：Linux 下 MySQL 表名大小写敏感
		default:
			return "" // ( 派生表、@变量、字面量等：本段放弃
		}
		// db.tbl：继续读下一段，最终只保留最后一段
		j := skipSQLSpace(s, i)
		if j < len(s) && s[j] == '.' {
			i = j + 1
			continue
		}
		break
	}
	return name
}