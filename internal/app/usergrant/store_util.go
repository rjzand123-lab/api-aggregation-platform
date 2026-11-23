// 库行值转换工具（store.go 专用）。
//
// 独立成文件的原因：mydb 返回的 map[string]any 值类型不统一（int64/float64/
// string/[]byte 都可能出现，取决于驱动层解析与是否经过缓存往返），
// 转换逻辑必须集中一处，否则各调用点各写一份、迟早出现「某条路径读不到值」。
package usergrant

import (
	"strconv"
	"strings"
)

// ---------------------------------------------------------------- 值转换

func asInt(v any) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	case []byte:
		n, _ := strconv.Atoi(strings.TrimSpace(string(x)))
		return n
	}
	return 0
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	}
	return 0
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}
