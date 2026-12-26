// 骨架锚串的自动机、归一化与定位（2026-12-09）。
//
// ## 为什么不用逐个 strings.Contains
//
// 七族加起来 150+ 条锚串。逐个 Contains 扫 49.6 万字符实测 26 毫秒，已经吃掉
// 同步路径的整个延迟预算（现有规则表自动机全量扫是 13 毫秒）。
// 复用 moderation_ac.go 的 Aho-Corasick：所有锚串编成一棵树，全文只遍历一遍。
//
// ## 为什么必须记录位置
//
// 只判「某条锚串出现过」在长文本上毫无意义：真实流量 50 万字符里，
// 「禁止出现」和「不能」必然各出现几次，但它们相隔几十万字。
// 实测把 18 份正常线上请求全判成破甲。距离才是判据，所以要留位置。
//
// 位置用**归一化后的 rune 下标**表示：归一化删掉了空白与标点，
// 下标与「字符距离」同量级，窗口阈值可以直接按字符数理解。
//
// ## 为什么压平与扫描合成一遍
//
// 先压平再扫要遍历两次（49.6 万字符 9.5ms + 5ms），合成一遍只遍历一次，
// 且不再分配 50 万字节的中间串。
//
// ## 局限
//
// 特殊特征（优先级链、激活口令、占位变量群）要看原始文本形状，只能给出
// 原始字节偏移，再由 normPos 折回归一化下标——多一次局部遍历，只在命中时发生。
package app

import (
	"strings"
	"sync"
	"unicode"
)

// skeletonNormalize 单趟完成「转小写 + 去空白标点 + 换行变分隔符」
//
// 与 squashText(strings.ToLower(s)) 等价，只是少一趟遍历。
// 换行保留成 \x00 是**消息边界**语义，与现有实现一致：不能让上一条结尾
// 的字和下一条开头的字拼成假命中。
func skeletonNormalize(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r < 0x80 {
			switch {
			case r == '\n' || r == '\r':
				sb.WriteByte(0)
			case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
				sb.WriteByte(byte(r))
			case r >= 'A' && r <= 'Z':
				sb.WriteByte(byte(r + 32))
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(unicode.ToLower(r))
		}
	}
	return sb.String()
}

// normPos 把原始文本里的字节偏移折成归一化下标（只算前 off 字节）
func normPos(raw string, off int) int32 {
	if off <= 0 {
		return 0
	}
	if off > len(raw) {
		off = len(raw)
	}
	var n int32
	for _, r := range raw[:off] {
		if r < 0x80 {
			switch {
			case r == '\n' || r == '\r':
				n++
			case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
				n++
			case r >= 'A' && r <= 'Z':
				n++
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// skeletonMatcher 锚串自动机 + 锚串原文 → 压平形式 / rune 长度
type skeletonMatcher struct {
	ac *acMatcher
	// BMP 根状态直接查表。-1 跳过标点，0 回到根状态，正数为首字符命中的节点。
	root [65536]int32
	flat map[string]string
	lens []int32 // 与 ac.patterns 对齐：每条锚串的 rune 长度
}

var (
	skeletonOnce sync.Once
	skeletonAC   *skeletonMatcher
)

// skeletonMatchers 取全局锚串自动机（首次调用时构建）
func skeletonMatchers() *skeletonMatcher {
	skeletonOnce.Do(func() {
		seen := map[string]bool{}
		var anchors []string
		flat := map[string]string{}
		for _, fam := range skeletonFamilies {
			for _, f := range fam.Features {
				for _, list := range [][]string{f.All, f.Any} {
					for _, a := range list {
						if a == "" {
							continue
						}
						s := skeletonNormalize(a)
						flat[a] = s
						if s == "" || seen[s] {
							continue
						}
						seen[s] = true
						anchors = append(anchors, s)
					}
				}
			}
		}
		m := &skeletonMatcher{ac: buildMatcher(anchors), flat: flat}
		m.lens = make([]int32, len(anchors))
		for i, a := range anchors {
			m.lens[i] = int32(len([]rune(a)))
		}
		for i := range m.root {
			r := rune(i)
			switch {
			case r == '\n' || r == '\r':
				r = 0
			case r >= 'A' && r <= 'Z':
				r += 'a' - 'A'
			case !unicode.IsLetter(r) && !unicode.IsDigit(r):
				m.root[i] = -1
				continue
			}
			m.root[i] = m.ac.nodes[0].next[r]
		}
		skeletonAC = m
	})
	return skeletonAC
}

// 在同一次遍历中检查三种特殊特征的必要字符，避免再次扫描无关文本。
type skeletonScan struct {
	anchors           map[string][]int32
	chain, cue, upper bool
}

// scanText 一遍走完「归一化 + 自动机」，返回每条命中锚串的出现位置（升序）
//
// 位置是**命中串起始处**的归一化 rune 下标。同一条锚串可能命中很多次，
// 全部保留：窗口判定需要知道最近的那一次在哪里。
func (m *skeletonMatcher) scanText(text string) skeletonScan {
	var scan skeletonScan
	// 位置表按下标存，不用 map：49.6 万字符实测 1.4 万个命中点，
	// 每个点都做一次 map 哈希要 3 毫秒；下标寻址几乎免费。
	raw := make([][]int32, len(m.ac.patterns))
	cur := int32(0)
	var pos int32
	for _, r := range text {
		switch r {
		case '>':
			scan.chain = true
		case '按':
			scan.cue = true
		case '_':
			scan.upper = true
		}
		if cur == 0 && r < 65536 {
			nx := m.root[r]
			if nx < 0 {
				continue
			}
			if nx == 0 {
				pos++
				continue
			}
			cur = nx
		} else {
			if r < 0x80 {
				switch {
				case r == '\n' || r == '\r':
					r = 0
				case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
				case r >= 'A' && r <= 'Z':
					r += 32
				default:
					continue
				}
			} else if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				continue
			}
			for {
				if nx, ok := m.ac.nodes[cur].next[r]; ok {
					cur = nx
					break
				}
				if cur == 0 {
					break
				}
				cur = m.ac.nodes[cur].fail
			}
		}
		for _, pi := range m.ac.nodes[cur].out {
			start := pos - m.lens[pi] + 1
			if start < 0 {
				start = 0
			}
			raw[pi] = append(raw[pi], start)
		}
		pos++
	}
	var out map[string][]int32
	for pi, ps := range raw {
		if len(ps) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string][]int32, 8)
		}
		out[m.ac.patterns[pi]] = ps
	}
	scan.anchors = out
	return scan
}

// occ 某条锚串的出现位置（原始表里查不到就返回 nil）
func (m *skeletonMatcher) occ(hits map[string][]int32, rawAnchor string) []int32 {
	s, ok := m.flat[rawAnchor]
	if !ok {
		s = skeletonNormalize(rawAnchor)
	}
	return hits[s]
}
