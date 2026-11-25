// 本文件由 tiers.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// atoiSafe 宽松整型解析
func atoiSafe(s string) int {
	n := 0
	neg := false
	started := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !started && (c == ' ' || c == '\t') {
			continue
		}
		if !started && c == '-' {
			neg = true
			started = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		started = true
		n = n*10 + int(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

// intOf 从 map 取 int（兼容 int64/string/float64）
func intOf(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case string:
		return atoiSafe(x)
	case []byte:
		return atoiSafe(string(x))
	}
	return 0
}

// strOf 从 map 取 string
func strOf(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

// intPtrOf 取可空 int（NULL 返回 nil，对应超级密钥/未绑定用户）
func intPtrOf(m map[string]any, key string) *int {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	n := intOf(m, key)
	return &n
}
