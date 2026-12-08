// 内容安全后台的纯工具函数（2026-12-09 从 moderation_admin.go 拆出）。
//
// 拆分理由：主文件加完「单条留证请求体」路由后到了 271 行，超过项目 240
// 行死线。这四个函数都是无状态解析/格式化，与 HTTP 处理无关，独立成文件后
// 主文件回到 200 行以内，改路由逻辑不必在这些小工具之间翻找。
package httpsrv

import "aiapigo/internal/app"

// idList map[int]bool → 升序 int 数组（前端渲染成逗号串）
func idList(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	// 手写插入排序：量级最多几十个 id，没必要引 sort
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// toIntOK 解析整数（缺字段/非数字返回 false，与 appInt 的「静默取 0」区分开）
func toIntOK(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case string:
		n := 0
		ok := false
		for _, c := range x {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
			ok = true
		}
		return n, ok
	}
	return 0, false
}

// normalizeIDCSV 把 "1,2, 3，4" 归一成 "1,2,3,4"（去重、只留正整数）
//
// 为什么要归一：管理员手填的串会带空格/全角逗号，甚至重复。原样存进去
// 会让 parseIntSet 每次解析都做同样的清理，而「存进去什么」与「实际生效
// 什么」不一致，排查时看库里的值会以为配置没生效。
func normalizeIDCSV(raw string) string {
	seen := map[int]bool{}
	out := []int{}
	for _, part := range splitAnyRaw(raw) {
		n := 0
		ok := false
		for _, c := range part {
			if c < '0' || c > '9' {
				ok = false
				break
			}
			n = n*10 + int(c-'0')
			ok = true
		}
		if !ok || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	s := ""
	for i, n := range out {
		if i > 0 {
			s += ","
		}
		s += app.Itoa(n)
	}
	return s
}

// splitAnyRaw 按逗号/空白切分（含全角逗号）
func splitAnyRaw(s string) []string {
	out := []string{}
	cur := ""
	flush := func() {
		if cur != "" {
			out = append(out, cur)
			cur = ""
		}
	}
	for _, c := range s {
		switch c {
		case ',', '，', ' ', '\t', '\r', '\n', '、':
			flush()
		default:
			cur += string(c)
		}
	}
	flush()
	return out
}
