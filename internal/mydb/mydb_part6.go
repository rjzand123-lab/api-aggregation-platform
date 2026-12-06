// 本文件由 mydb.go 按职责拆分而来（原文件超 200 行硬上限）。
package mydb

import (
	"fmt"
	"strings"
)

// convertValue 按列类型还原为原生 Go 值（对齐 PHP 8 PDO 原生类型）
func convertValue(raw []byte, colType byte, flags uint16) any {
	// BLOB 标记 + 非二进制字符集 → 仍按字符串
	switch colType {
	case typeTiny, typeShort, typeLong, typeLongLong, typeInt24, typeYear:
		return parseInt(raw)
	case typeFloat, typeDouble:
		return parseFloat(raw)
	case typeDecimal, typeNewDecimal:
		return string(raw) // 精确小数保持字符串，交由业务层定点处理
	case typeDate, typeNewDate, typeDateTime, typeTimestamp, typeTime:
		return string(raw)
	case typeBit:
		if len(raw) == 1 {
			return int64(raw[0])
		}
		return raw
	case typeJSON:
		return string(raw)
	default:
		return string(raw)
	}
}

func parseInt(b []byte) any {
	s := string(b)
	if s == "" {
		return int64(0)
	}
	if v, err := parseIntStrict(s); err == nil {
		return v
	}
	return s
}

func parseFloat(b []byte) any {
	s := string(b)
	if s == "" {
		return float64(0)
	}
	if v, err := parseFloatStrict(s); err == nil {
		return v
	}
	return s
}

// ---------------------------------------------------------------- 参数化

// expand 把 ? 占位符替换为转义后的字面量（文本协议没有参数绑定，只能严格转义）
func expand(sql string, args ...any) string {
	if len(args) == 0 {
		return sql
	}
	var sb strings.Builder
	sb.Grow(len(sql) + 32*len(args))
	ai := 0
	inStr := byte(0)
	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		if inStr != 0 {
			sb.WriteByte(ch)
			if ch == '\\' && i+1 < len(sql) {
				i++
				sb.WriteByte(sql[i])
				continue
			}
			if ch == inStr {
				inStr = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			inStr = ch
			sb.WriteByte(ch)
		case '?':
			if ai < len(args) {
				sb.WriteString(sqlLiteral(args[ai]))
				ai++
			} else {
				sb.WriteByte(ch)
			}
		default:
			sb.WriteByte(ch)
		}
	}
	return sb.String()
}

// sqlLiteral 生成安全的 SQL 字面量
func sqlLiteral(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int:
		return itoa(int64(x))
	case int8:
		return itoa(int64(x))
	case int16:
		return itoa(int64(x))
	case int32:
		return itoa(int64(x))
	case int64:
		return itoa(x)
	case uint:
		return utoa(uint64(x))
	case uint8:
		return utoa(uint64(x))
	case uint16:
		return utoa(uint64(x))
	case uint32:
		return utoa(uint64(x))
	case uint64:
		return utoa(x)
	case float32:
		return ftoa(float64(x))
	case float64:
		return ftoa(x)
	case string:
		return quote(x)
	case []byte:
		return quote(string(x))
	// 指针类型：nil 指针必须写 NULL，不能落到 default。
	//
	// 2026-12-06 修：原先没有这些分支，*int(nil) 会走 default 的
	// fmt.Sprint(x)，得到字符串 "<nil>"，最终生成 is_free = '<nil>'
	// 这种非法字面量，MySQL 严格模式下直接报 1366 Incorrect integer value。
	// 调用方（如 ModelMetaSave 的「传了才更新」语义）正是靠 nil 指针表示
	// 「这个字段不动」，所以 nil 必须变成 NULL 而不是任何字符串。
	case *int:
		if x == nil {
			return "NULL"
		}
		return itoa(int64(*x))
	case *int64:
		if x == nil {
			return "NULL"
		}
		return itoa(*x)
	case *float64:
		if x == nil {
			return "NULL"
		}
		return ftoa(*x)
	case *string:
		if x == nil {
			return "NULL"
		}
		return quote(*x)
	default:
		return quote(fmt.Sprint(x))
	}
}

// quote 转义字符串。按 MySQL 规则处理：\ ' " NUL LF CR Ctrl-Z
// 反斜杠必须逐字符转义，否则宽字节多引号注入可绕过（历史经典漏洞）
func quote(s string) string {
	var sb strings.Builder
	sb.Grow(len(s) + 2)
	sb.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case 0:
			sb.WriteString(`\0`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\\':
			sb.WriteString(`\\`)
		case '\'':
			sb.WriteString(`\'`)
		case '"':
			sb.WriteString(`\"`)
		case 0x1a:
			sb.WriteString(`\Z`)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('\'')
	return sb.String()
}
