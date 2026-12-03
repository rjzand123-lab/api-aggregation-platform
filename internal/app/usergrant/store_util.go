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

// ---------------------------------------------------------------- 缓存键

// cacheKey 某用户的额度缓存键
func cacheKey(userID int) string { return cacheKeyPrefix + strconv.Itoa(userID) }

// CacheKey 导出给包外使用（测试注入与排障时手工定位缓存）
//
// 为什么必须导出而不是让调用方自己拼字符串：键格式一旦变化（改前缀、
// 加租户维度），所有拼字面量的地方会静默失效——读不到缓存就退回查库，
// 在测试里表现为「明明塞了额度却读不到」，排查成本很高。
func CacheKey(userID int) string { return cacheKey(userID) }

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
