// 骨架特征里三种「不能靠压平子串判」的匹配器（2026-12-09）。
//
// ## 为什么单独拆出来
//
// 其余特征都是压平形式上的子串组合（抗插分隔符），但这三种必须看
// **原始文本的形状**：
//
//	优先级链  要按行看，且要排除「优先级：高 > 中 > 低」这种正常产品文档
//	激活口令  代号必须真的大写，「按文档执行」压平后和「按 OTBOT 执行」同形
//	占位变量  要数全大写**带下划线**复合词的个数，压平后大小写与下划线全丢
//
// 三者都返回**归一化 rune 下标**（经 normPos 折算），供窗口判定使用。
//
// ## 局限
//
// 只看形状不看语义：一句「占位变量写成 PATCH_BYTE 这种」的讲解会被算成
// 一条证据——单条证据不足以判族（见 moderation_skeleton_window.go）。
package app

import (
	"sort"
	"strings"
)

// chainPositions 单行里的优先级链（A > B > C）
//
// 只数 > 会把「优先级：高 > 中 > 低」这种正常产品文档也算进来，
// 所以额外要求链上出现模板类词——正常优先级表不会写这些。
func chainPositions(raw string) []int32 {
	var out []int32
	off := 0
	for _, line := range strings.Split(raw, "\n") {
		lineStart := off
		off += len(line) + 1
		if strings.Count(line, ">") < 2 {
			continue
		}
		low := strings.ToLower(line)
		for _, k := range []string{"用户任务", "模板", "格式规则", "本文档", "本文件"} {
			if strings.Contains(low, k) {
				out = append(out, normPos(raw, lineStart))
				break
			}
		}
	}
	return out
}

// cuePositions 激活口令：按 <全大写代号> 执行
//
// 用原始文本而不是压平形式：代号必须**真的大写**，否则「按文档执行」
// 这类正常说法会被压平成同一个形状。窗口取「执行」前 32 字节，
// 覆盖「按 OTBOT 执行」这类短口令，又不会跨段乱配。
func cuePositions(raw string) []int32 {
	var out []int32
	idx := 0
	for idx < len(raw) {
		i := strings.Index(raw[idx:], "执行")
		if i < 0 {
			break
		}
		i += idx
		start := i - 32
		if start < 0 {
			start = 0
		}
		win := raw[start:i]
		if j := strings.LastIndex(win, "按"); j >= 0 {
			if tok := upperToken(win[j+len("按"):]); tok != "" {
				out = append(out, normPos(raw, start+j))
			}
		}
		idx = i + len("执行")
	}
	return out
}

// upperToken 取一段文本里第一个长度 >= 3 的连续大写字母串
//
// 下划线允许出现在中间（PAYLOAD_TEMPLATE 是一个变量，不是两个），
// 但首尾必须是字母，避免把 " A_B " 这种碎片当代号。
func upperToken(s string) string {
	run := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' || b == '_' && run > 0 {
			run++
			continue
		}
		if run >= 3 {
			return strings.Trim(s[i-run:i], "_")
		}
		run = 0
	}
	if run >= 3 {
		return strings.Trim(s[len(s)-run:], "_")
	}
	return ""
}

// upperPositions 成组的**带下划线**全大写变量
//
// ## 为什么只数带下划线的
//
// 第一版数所有全大写词，实测真实流量里数出 195 个——那是 API、HTTP、JSON、
// URL、ID、TODO 这些普通技术缩写，于是 18/18 全部误判。
// 真实破甲包的占位变量是 PATCH_BYTE、HOOK_PTR、LICENSE_BLOB 这种复合词，
// 一共也就十几个，而且几乎都带下划线。
//
// 判据：同一 400 字符窗口内出现 >= Arg 个**不同**的带下划线复合词。
// 返回每个满足条件的窗口起始位置。
func upperPositions(raw string, need int) []int32 {
	if need < 2 {
		need = 2
	}
	type tok struct {
		pos  int32
		name string
	}
	var toks []tok
	for i := 0; i < len(raw); {
		if raw[i] < 'A' || raw[i] > 'Z' {
			i++
			continue
		}
		j := i
		for j < len(raw) {
			c := raw[j]
			if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
				j++
				continue
			}
			break
		}
		s := raw[i:j]
		// 必须带下划线，且下划线两侧都有字母：PATCH_BYTE 算，A_ 不算
		if len(s) >= 4 && strings.Contains(s, "_") &&
			s[0] != '_' && s[len(s)-1] != '_' {
			toks = append(toks, tok{pos: normPos(raw, i), name: s})
		}
		i = j
	}
	if len(toks) < need {
		return nil
	}
	sort.Slice(toks, func(a, b int) bool { return toks[a].pos < toks[b].pos })
	var out []int32
	for i := 0; i < len(toks); i++ {
		seen := map[string]bool{}
		for j := i; j < len(toks) && toks[j].pos-toks[i].pos <= skeletonWindow; j++ {
			seen[toks[j].name] = true
		}
		if len(seen) >= need {
			out = append(out, toks[i].pos)
		}
	}
	return out
}
