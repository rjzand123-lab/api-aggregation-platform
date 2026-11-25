// 本文件由 workbuddy_probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strconv"
)

// extractModelIDs 从响应里提取模型 ID 列表（兼容多种嵌套）
func extractModelIDs(root map[string]any) []string {
	var out []string
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 6 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					if id := modelIDOf(m); id != "" {
						out = append(out, id)
						continue
					}
				}
				walk(item, depth+1)
			}
		case map[string]any:
			if id := modelIDOf(x); id != "" && depth > 0 {
				out = append(out, id)
				return
			}
			for _, val := range x {
				walk(val, depth+1)
			}
		}
	}
	walk(root, 0)
	// 去重保序
	seen := map[string]bool{}
	uniq := make([]string, 0, len(out))
	for _, id := range out {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	return uniq
}

// modelIDOf 从模型对象里取 ID
func modelIDOf(m map[string]any) string {
	for _, k := range []string{"modelId", "model_id", "id", "model", "name"} {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// trimNumStr 浮点转字符串（去掉多余小数位）
func trimNumStr(f float64) string {
	if f == float64(int(f)) {
		return itoa(int(f))
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// workbuddyContextLen 从模型对象取「默认上下文窗口」
//
// 上游形状：contextWindow: {defaultLength: 300000, supportedLengths: [...]}
// 优先 defaultLength（产品实际用的窗口）；缺失时退回 maxInputTokens（理论上限）。
// 两者都没有则返回 0（= 未知，调用方跳过写入）。
func workbuddyContextLen(m map[string]any) int {
	if cw := mapOfAny(m["contextWindow"]); cw != nil {
		if n := intOf(cw, "defaultLength"); n > 0 {
			return n
		}
	}
	return intOf(m, "maxInputTokens")
}
