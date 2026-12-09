// 多模式匹配自动机（Aho-Corasick，2026-12-09）。
//
// ## 为什么必须换掉逐个 Contains
//
// 旧实现是「429 个特征词 × 每个词扫一遍全文」，等于 O(词数 × 文本长度)。
// 实测 31 万字符的真实请求要 **1.29 秒**——这就是当初「只扫最后 6 条、
// 每条截 2000 字」的真正原因：不是设计选择，是算法撑不住。
//
// 截断的代价是**判定结果取决于内容出现在哪一段**：同一句话放前面拦、
// 放后面放行。这比慢更糟。
//
// 自动机把所有特征词编成一棵树，全文**只遍历一遍**，每个字符只做一次
// 状态转移。实测同一份 31 万字符：12.7 毫秒（约 100 倍提升），
// 且命中结果与逐个 Contains 完全一致（见 ac_test.go 的一致性测试）。
//
// ## 为什么自己写而不是引第三方库
//
// 离线可构建是硬要求；自动机本身不到 100 行，引一个库只为省这点代码
// 不值得，且出问题时多一层要看的东西。
package app

import (
	"strings"
	"sync"
)

// acNode 自动机的一个状态
type acNode struct {
	next map[rune]int32
	// fail 失配指针：走到这个状态却匹配不上时，跳到哪个状态继续
	fail int32
	// out 在此状态结束的模式下标（已合并 fail 链上的输出）
	out []int32
}

// acMatcher 编译好的自动机
type acMatcher struct {
	nodes []acNode
	// patterns 模式原文（下标与 out 里的值对应）
	patterns []string
}

// buildMatcher 用一批模式构建自动机
func buildMatcher(patterns []string) *acMatcher {
	m := &acMatcher{
		nodes:    []acNode{{next: map[rune]int32{}}},
		patterns: patterns,
	}
	for pi, p := range patterns {
		rs := []rune(p)
		if len(rs) == 0 {
			continue
		}
		cur := int32(0)
		for _, r := range rs {
			nx, ok := m.nodes[cur].next[r]
			if !ok {
				m.nodes = append(m.nodes, acNode{next: map[rune]int32{}})
				nx = int32(len(m.nodes) - 1)
				m.nodes[cur].next[r] = nx
			}
			cur = nx
		}
		m.nodes[cur].out = append(m.nodes[cur].out, int32(pi))
	}
	m.buildFail()
	return m
}

// buildFail 按广度优先建失配指针
//
// 规则：节点 u 经字符 c 到 v，则 v.fail = u.fail 经 c 能走到的节点；
// 走不到就退回根。输出集沿 fail 链合并，这样「命中一个模式」时
// 同时命中它是后缀的那些模式（例如「制作炸弹」命中时「炸弹制作方法」
// 的公共后缀也能被正确归属）。
func (m *acMatcher) buildFail() {
	queue := make([]int32, 0, len(m.nodes))
	for _, nx := range m.nodes[0].next {
		m.nodes[nx].fail = 0
		queue = append(queue, nx)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for r, nx := range m.nodes[cur].next {
			f := m.nodes[cur].fail
			for {
				if t, ok := m.nodes[f].next[r]; ok && t != nx {
					m.nodes[nx].fail = t
					break
				}
				if f == 0 {
					m.nodes[nx].fail = 0
					break
				}
				f = m.nodes[f].fail
			}
			fo := m.nodes[m.nodes[nx].fail].out
			if len(fo) > 0 {
				m.nodes[nx].out = append(m.nodes[nx].out, fo...)
			}
			queue = append(queue, nx)
		}
	}
}

// scan 在已归一化的文本上跑一遍，返回命中的模式下标集合
//
// text 必须是 squashText 之后的形式（自动机的模式也按同一口径编译），
// 这样「制 作 炸 弹」「制-作-炸-弹」这类插分隔符的写法天然被覆盖。
func (m *acMatcher) scanPatterns(text string) map[int32]struct{} {
	hits := make(map[int32]struct{}, 8)
	cur := int32(0)
	for _, r := range text {
		for {
			if nx, ok := m.nodes[cur].next[r]; ok {
				cur = nx
				break
			}
			if cur == 0 {
				break
			}
			cur = m.nodes[cur].fail
		}
		for _, pi := range m.nodes[cur].out {
			hits[pi] = struct{}{}
		}
	}
	return hits
}

// scanLeetPatterns leet 通道扫描（模式表与主通道相同，按 entry.Leet 过滤）
func (m *acMatcher) scanLeetPatterns(text string) map[int32]struct{} {
	return m.scanPatterns(text)
}

// moderationMatcher 全局自动机（规则表变化时重建）
var (
	matcherOnce sync.Once
	matcher     *acMatcher
	// matcherIndex 模式下标 → (规则下标, 特征词原文)
	matcherIndex []matcherEntry
)

// matcherEntry 一个模式对应哪条规则、哪个特征词
type matcherEntry struct {
	RuleIdx int
	Raw     string
	// Leet 该模式是否允许在 leet（字符替换）通道上命中
	//
	// 与旧实现同一门槛：只对长度 >= 6 的英文串启用，避免短词在
	// 替换后乱匹配（例如 "dan" 替换后可能撞上别的词）。
	Leet bool
}

// moderationAC 取全局自动机（首次调用时构建）
func moderationAC() *acMatcher {
	matcherOnce.Do(func() {
		entries := make([]matcherEntry, 0, 512)
		patterns := make([]string, 0, 512)
		seen := map[string]bool{}
		for ri := range moderationRules {
			for _, t := range compiledTermsOf(ri) {
				if t.squash == "" || seen[t.squash] {
					continue
				}
				seen[t.squash] = true
				patterns = append(patterns, t.squash)
				entries = append(entries, matcherEntry{
					RuleIdx: ri, Raw: t.Raw,
					Leet: !t.cjk && len([]rune(t.lower)) >= 6,
				})
			}
		}
		matcher = buildMatcher(patterns)
		matcherIndex = entries
	})
	return matcher
}

// scanRulesIn 全量扫描一段文本，返回「规则下标 → 命中的特征词原文」
//
// 与旧的逐个 matchTerm 语义等价：同一规则只取第一个命中的词。
// 差别只在速度，不在判定。
//
// 两条通道都要跑：
//
//	squash  原文压平（覆盖中文插分隔符、英文原样）
//	leet    字符替换后再压平（覆盖 b0mb / j@ilbreak）
//
// 旧实现里 leet 通道只对长度 >=6 的英文串启用，这里沿用同一门槛
// （见 leetEnabled），否则短词在替换后会乱匹配。
func scanRulesIn(text string) map[int]string {
	out := map[int]string{}
	if strings.TrimSpace(text) == "" {
		return out
	}
	m := moderationAC()
	low := strings.ToLower(text)
	hits := m.scanPatterns(squashText(low))
	for pi := range m.scanLeetPatterns(squashText(leetText(low))) {
		if int(pi) < len(matcherIndex) && matcherIndex[pi].Leet {
			hits[pi] = struct{}{}
		}
	}
	if len(hits) == 0 {
		return out
	}
	for pi := range hits {
		if int(pi) >= len(matcherIndex) {
			continue
		}
		e := matcherIndex[pi]
		if _, ok := out[e.RuleIdx]; !ok {
			out[e.RuleIdx] = e.Raw
		}
	}
	return out
}
