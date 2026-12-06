// SQL 字节级扫描原语与关键字识别（供 tablestats_sql.go 使用）。
//
// 拆成独立文件是因为提取器本身（tablestats_sql.go）已接近 200 行目标线：
// 一边是「认哪些关键字」，一边是「怎么安全地跳过字符串/注释」，职责不同。
//
// 全部函数都是纯函数、零分配、不做正则，可在热路径直接调用。
// 关键字比较刻意不用 strings.EqualFold / strings.ToLower：
// 前者带 Unicode 折叠，后者会为大小写混合的标识符分配内存。
package app

// kwOf 把标识符映射成关键字编号；不是关键字返回 kwNone。
//
// 只做 ASCII 大小写折叠（SQL 关键字全是 ASCII），先按长度分派，
// 每个关键字最多比较一次。
func kwOf(w string) int {
	switch len(w) {
	case 4:
		switch {
		case eqFoldASCII(w, "from"):
			return kwFrom
		case eqFoldASCII(w, "join"):
			return kwJoin
		case eqFoldASCII(w, "into"):
			return kwInto
		}
	case 6:
		switch {
		case eqFoldASCII(w, "select"):
			return kwSelect
		case eqFoldASCII(w, "insert"):
			return kwInsert
		case eqFoldASCII(w, "delete"):
			return kwDelete
		case eqFoldASCII(w, "update"):
			return kwUpdate
		}
	case 7:
		if eqFoldASCII(w, "replace") {
			return kwReplace
		}
	}
	return kwNone
}

// kwStopOf 引入词后面不可能是表名的词（MySQL 修饰词与伪表名）。
//
// 这些词出现在 FROM 之后时若当成表名会污染统计，例如
// "SELECT * FROM dual"（无表访问）或 "INSERT IGNORE INTO t"。
func kwStopOf(w string) bool {
	switch len(w) {
	case 4:
		return eqFoldASCII(w, "dual") || eqFoldASCII(w, "only") || eqFoldASCII(w, "quick")
	case 5:
		return eqFoldASCII(w, "delay") || eqFoldASCII(w, "delayed")
	case 6:
		return eqFoldASCII(w, "ignore")
	case 7:
		return eqFoldASCII(w, "outfile") || eqFoldASCII(w, "dumpfile")
	case 9:
		return eqFoldASCII(w, "sql_cache")
	case 11:
		return eqFoldASCII(w, "low_priority") || eqFoldASCII(w, "high_priority")
	case 12:
		return eqFoldASCII(w, "sql_no_cache") || eqFoldASCII(w, "straight_join")
	case 15:
		return eqFoldASCII(w, "sql_big_result")
	case 16:
		return eqFoldASCII(w, "sql_small_result")
	case 18:
		return eqFoldASCII(w, "sql_buffer_result")
	case 20:
		return eqFoldASCII(w, "sql_calc_found_rows")
	}
	return false
}

// eqFoldASCII 大小写不敏感（仅 ASCII）比较，长度不等直接返回 false。
func eqFoldASCII(w, lit string) bool {
	if len(w) != len(lit) {
		return false
	}
	for i := 0; i < len(w); i++ {
		c := w[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lit[i] {
			return false
		}
	}
	return true
}

func isSQLIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isSQLIdentChar(c byte) bool {
	return isSQLIdentStart(c) || (c >= '0' && c <= '9')
}

// skipSQLQuoted 跳过 '...' / "..." / `...`，返回收尾引号之后的下标。
// 反斜杠转义按 MySQL 默认（NO_BACKSLASH_ESCAPES 未开启）处理；未闭合就吞到末尾。
func skipSQLQuoted(s string, i int) int {
	q := s[i]
	i++
	for i < len(s) {
		switch s[i] {
		case '\\':
			i += 2
			continue
		case q:
			return i + 1
		}
		i++
	}
	return len(s)
}

// skipSQLLine 跳过 -- 或 # 开头的行注释（到行尾）
func skipSQLLine(s string, i int) int {
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

// skipSQLBlock 跳过 /* ... */ 块注释
func skipSQLBlock(s string, i int) int {
	i += 2
	for i+1 < len(s) {
		if s[i] == '*' && s[i+1] == '/' {
			return i + 2
		}
		i++
	}
	return len(s)
}

// skipSQLSpace 跳过空白与注释
func skipSQLSpace(s string, i int) int {
	for i < len(s) {
		switch c := s[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			i = skipSQLBlock(s, i)
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			i = skipSQLLine(s, i)
		default:
			return i
		}
	}
	return i
}

// ---------------------------------------------------------------- 去重缓冲

// tableWalk 去重缓冲。定长数组，放栈上，不分配。
type tableWalk struct {
	names  [maxTablesPerSQL]string
	writes [maxTablesPerSQL]bool
	n      int
}

// emit 去重后交给 sink；同一张表同一方向只回调一次。
func (w *tableWalk) emit(name string, write bool, sink tableSink) {
	for i := 0; i < w.n; i++ {
		if w.names[i] == name && w.writes[i] == write {
			return
		}
	}
	if w.n >= maxTablesPerSQL {
		return
	}
	w.names[w.n] = name
	w.writes[w.n] = write
	w.n++
	sink.hit(name, write)
}