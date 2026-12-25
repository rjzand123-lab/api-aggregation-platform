// session_bindings 查询结果的脱敏与过滤参数解析（从存储读写文件按职责拆出）。
package app

import (
	"strings"
	"time"
)

// sanitizeSessionBindingRows 仅保留白名单列（表本身无凭据列，双保险脱敏）。
func sanitizeSessionBindingRows(rows []map[string]any) []map[string]any {
	allowed := map[string]bool{
		"id": true, "session_id": true, "client_key_id": true, "user_id": true,
		"channel_id": true, "provider_id": true, "account_id": true, "account_key": true,
		"upstream_model": true, "public_model": true, "capability_snapshot_id": true,
		"created_at": true, "last_used_at": true, "expires_at": true,
		"bind_generation": true, "invalidated_reason": true, "is_active": true,
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		m := make(map[string]any, len(r))
		for k, v := range r {
			if allowed[k] {
				m[k] = v
			}
		}
		out = append(out, m)
	}
	return out
}

// sessionTimeSQL 时间转 SQL 文本；零值写 NULL。
func sessionTimeSQL(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.In(time.Local).Format("2006-01-02 15:04:05")
}

func nullablePositiveInt(v int) any {
	if v <= 0 {
		return nil
	}
	return v
}

func nullablePositiveInt64(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func bindingFilterStr(filter map[string]any, key string) string {
	if filter == nil {
		return ""
	}
	if s, ok := filter[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func bindingFilterInt(filter map[string]any, key string) int {
	if filter == nil {
		return 0
	}
	v, ok := filter[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		return atoiSafe(strings.TrimSpace(x))
	}
	return 0
}

func bindingFilterBool(filter map[string]any, key string) (bool, bool) {
	if filter == nil {
		return false, false
	}
	v, ok := filter[key]
	if !ok || v == nil {
		return false, false
	}
	switch x := v.(type) {
	case bool:
		return x, true
	case int:
		return x != 0, true
	case int64:
		return x != 0, true
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		if s == "1" || s == "true" {
			return true, true
		}
		if s == "0" || s == "false" {
			return false, true
		}
	}
	return false, false
}
