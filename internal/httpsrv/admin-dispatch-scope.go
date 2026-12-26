// 调度配置 random_assign_scope（上游账号随机分配适用范围）的校验与归一。
//
// 从 admin-dispatch.go 拆出：配置读取要输出解析后的对象，写入要同时接受
// JSON 字符串与对象两种形态，校验逻辑独立成文件便于单测。
package httpsrv

import (
	"encoding/json"
	"strings"

	"aiapigo/internal/app"
)

const randomAssignScopeKey = "random_assign_scope"

// randomAssignScope 随机分配适用范围：protocols 为渠道协议，tiers 为档位。
// 数组为空表示不限制该维度；两个维度都为空 = 不限范围。
type randomAssignScope struct {
	Protocols []string `json:"protocols"`
	Tiers     []string `json:"tiers"`
}

// emptyRandomAssignScope 返回空配置对象（数组必须为空数组而不是 null）。
func emptyRandomAssignScope() map[string]any {
	return map[string]any{"protocols": []string{}, "tiers": []string{}}
}

// randomAssignScopeOf 把 settings 里保存的 JSON 字符串解析成接口返回对象。
func randomAssignScopeOf(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return emptyRandomAssignScope()
	}
	var sc randomAssignScope
	if err := json.Unmarshal([]byte(raw), &sc); err != nil {
		return emptyRandomAssignScope()
	}
	if sc.Protocols == nil {
		sc.Protocols = []string{}
	}
	if sc.Tiers == nil {
		sc.Tiers = []string{}
	}
	return map[string]any{"protocols": sc.Protocols, "tiers": sc.Tiers}
}

// normalizeRandomAssignScope 校验并归一 random_assign_scope 配置值。
//
// 入参允许 JSON 字符串或 JSON 对象；空串/空对象归一为空数组（=不限）。
// 返回规范化后的 JSON 字符串，errMsg 非空表示非法。
func normalizeRandomAssignScope(raw any) (string, string) {
	var obj map[string]any
	switch x := raw.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s != "" {
			if err := json.Unmarshal([]byte(s), &obj); err != nil {
				return "", "random_assign_scope 必须是合法的 JSON 对象"
			}
		}
	case map[string]any:
		obj = x
	default:
		return "", "random_assign_scope 必须是对象或 JSON 字符串"
	}
	if obj == nil {
		obj = map[string]any{}
	}
	protocols, msg := normalizeScopeStringList(obj["protocols"], "protocols", 32, 64, nil)
	if msg != "" {
		return "", msg
	}
	allowedTiers := map[string]bool{"0": true, "1": true, "2": true, "3": true, "4": true}
	tiers, msg := normalizeScopeStringList(obj["tiers"], "tiers", 8, 2, allowedTiers)
	if msg != "" {
		return "", msg
	}
	out, _ := json.Marshal(randomAssignScope{Protocols: protocols, Tiers: tiers})
	return string(out), ""
}

// normalizeScopeStringList 把字符串数组去空白、去重并校验长度与取值。
func normalizeScopeStringList(raw any, field string, maxItems, maxLen int, allowed map[string]bool) ([]string, string) {
	if raw == nil {
		return []string{}, ""
	}
	items, ok := scopeAnyList(raw)
	if !ok {
		return nil, "random_assign_scope." + field + " 必须是字符串数组"
	}
	if len(items) > maxItems {
		return nil, "random_assign_scope." + field + " 最多 " + app.Itoa(maxItems) + " 项"
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return nil, "random_assign_scope." + field + " 必须是字符串数组"
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if len(s) > maxLen {
			return nil, "random_assign_scope." + field + " 元素过长（最多 " + app.Itoa(maxLen) + " 个字符）"
		}
		if allowed != nil {
			if !allowed[s] {
				return nil, "random_assign_scope.tiers 只能是 0/1/2/3/4"
			}
		} else if !validScopeProtocol(s) {
			return nil, "random_assign_scope.protocols 含有非法字符：" + s
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, ""
}

// scopeAnyList 统一 []any / []string 两种切片形态。
func scopeAnyList(raw any) ([]any, bool) {
	switch x := raw.(type) {
	case []any:
		return x, true
	case []string:
		out := make([]any, 0, len(x))
		for _, s := range x {
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

// validScopeProtocol 渠道协议 id 仅允许字母、数字、下划线与连字符。
func validScopeProtocol(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}
