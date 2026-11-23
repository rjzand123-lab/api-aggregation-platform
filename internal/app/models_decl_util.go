// /v1/models 解析用的通用小工具
//
// 为什么单独成文件：这些是「任意 JSON → Go 值」的转换工具，
// 与「解析哪家上游的能力声明」这个业务逻辑无关，混在一起会让
// models_decl.go 既描述三家格式差异、又夹杂类型转换样板代码。
package app

import "strings"

// boolPtr 布尔指针辅助
func boolPtr(v bool) *bool { return &v }

// boolOfAny 把任意形态转 bool（只认真布尔与 "true"/"false" 字符串）
//
// 返回 ok=false 表示无法判定（调用方据此保留「未知」而不是当 false）。
func boolOfAny(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "yes", "1":
			return true, true
		case "false", "no", "0":
			return false, true
		}
	}
	return false, false
}

// strListOf 把 []any / []string 归一成 []string（忽略非字符串项）
func strListOf(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	case string:
		if t != "" {
			return []string{t}
		}
	}
	return nil
}

// ThinkCapabilityFromDecl 由 /v1/models 声明推导思考能力
//
// 返回 ok=false 表示声明里没有足够信息，调用方应改为行为探测。
//
// 注意：声明能告诉我们「支持思考」和「用哪个字段」，但**无法告诉我们
// 能不能关闭思考**（实测 moss 声明里没有任何线索，却明确拒绝关闭）。
// 因此 CanDisable 一律留 false，交由行为探测或运行时学习补齐——
// 这是刻意保守：宁可多试一次，也不要误判成「能关」然后给客户端错结果。
func ThinkCapabilityFromDecl(decl ModelsDeclCaps) (ThinkCapability, bool) {
	if decl.Reasoning == nil && decl.ThinkForm == "" {
		return ThinkCapability{}, false
	}
	cap := ThinkCapability{}
	if decl.ThinkForm != "" {
		cap.Form = decl.ThinkForm
	} else {
		// 声明说支持思考但没说形态：按最通用的推断
		cap.Form = FormThinkingObject
	}
	if decl.Reasoning != nil {
		cap.DefaultOn = *decl.Reasoning
	}
	// CanDisable 故意不设 true（见函数注释）
	return cap, cap.Known()
}

// boolVal 指针布尔 → 值（nil 视为 false）
func boolVal(v *bool) bool {
	return v != nil && *v
}
