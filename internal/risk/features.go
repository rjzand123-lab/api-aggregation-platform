package risk

import (
	"strings"
	"unicode"
)

const FeatureBuckets = 4096

// featureSampleRunes 特征只看前若干字符。
//
// 统计模型的作用是给「整段文本像不像某类请求」一个连续分数，而不是定位
// 具体违规片段（那由规则负责）。超长文本若全量生成 n-gram，成本随长度线性
// 放大：实测 6 万字符要 88ms，会拖慢同步路径。取样 2000 字符后
// 单次特征开销稳定在 0.3ms 量级，与全文长度无关；
// 且规则检测仍然覆盖全文，不存在「只扫前段」的漏检。
const featureSampleRunes = 2000

// Features 返回稳定的哈希特征。训练与推理共用此函数，禁止在 Python 里
// 另写一套分词。特征包括英文词、CJK 二元/三元片段和少量语境标记。
// sampleForFeatures 在归一化之前截断：归一化本身也是 O(长度)，
// 先截断可以省掉长文本上的整趟扫描。
func sampleForFeatures(text string) string {
	if rs := []rune(text); len(rs) > featureSampleRunes {
		return string(rs[:featureSampleRunes])
	}
	return text
}

func Features(text string, ctx Context, intent Intent) map[int]float64 {
	n := Normalize(sampleForFeatures(text))
	out := make(map[int]float64, 48)
	// 直接用 FNV-1a 的整数运算，不 new 一个 hash 对象再 Write：
	// 旧写法每个 n-gram 都要分配一次 hasher 与字节切片，长文本上是主要分配来源。
	add := func(s string, w float64) {
		if s == "" {
			return
		}
		const offset, prime = 2166136261, 16777619
		h := uint32(offset)
		for i := 0; i < len(s); i++ {
			h ^= uint32(s[i])
			h *= prime
		}
		out[int(h%FeatureBuckets)] += w
	}
	add("ctx:"+string(ctx), 1)
	add("intent:"+string(intent), 1)
	var cjk []rune
	flushCJK := func() {
		for n := 1; n <= 3 && len(cjk) >= n; n++ {
			for i := 0; i+n <= len(cjk); i++ {
				add(string(cjk[i:i+n]), 1)
			}
		}
		cjk = cjk[:0]
	}
	for _, word := range strings.FieldsFunc(n, func(r rune) bool {
		if unicode.Is(unicode.Han, r) {
			return false
		}
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		flushCJK()
		if len(word) > 24 {
			word = word[:24]
		}
		add("w:"+word, 1.2)
		rs := []rune(word)
		for n := 3; n <= 5; n++ {
			for i := 0; i+n <= len(rs); i++ {
				add("g:"+string(rs[i:i+n]), 0.45)
			}
		}
	}
	// FieldsFunc 会把连续汉字作为一个 word；单独重新扫描 CJK。
	cjk = cjk[:0]
	for _, r := range n {
		if unicode.Is(unicode.Han, r) {
			cjk = append(cjk, r)
		} else {
			flushCJK()
		}
	}
	flushCJK()
	return out
}

func dot(weights []float64, feats map[int]float64) float64 {
	sum := 0.0
	for i, v := range feats {
		if i >= 0 && i < len(weights) {
			sum += weights[i] * v
		}
	}
	return sum
}
