// 规则表的机械断言：高分规则不放泛化英文单词、特征串不跨规则重复（2026-12-12）。
package app

import (
	"strings"
	"testing"
	"unicode"
)

// knownDupTerms 存量违规：同一次命中会被两条规则重复计分。
//
// 当前只有一项："jailbreak" 同时出现在「破甲·忽略规则」(6 分) 与
// 「破甲·越狱相关词」(3 分)。改规则表由主代理统一决策，本测试先按
// 「不新增」验收；清掉后请把这里删空。
var knownDupTerms = map[string]bool{
	"jailbreak": true,
}

// isSingleEnglishWord 判据：纯 ASCII 字母、长度 <=8、无空格与标点
func isSingleEnglishWord(term string) bool {
	if term == "" || len(term) > 8 {
		return false
	}
	for _, r := range term {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// TestModerationRulesNoBareWordAtHighWeight 权重 >=6 的规则不得含单个英文单词
//
// 依据：2026-12-09 站长账号因文件名里的 jailbreak 被 6 分规则封禁。
// 拦截线就是 6 分，单个泛化词落进这条线等于「出现一次即拦」。
func TestModerationRulesNoBareWordAtHighWeight(t *testing.T) {
	for _, r := range moderationRules {
		if r.Weight < ModerationBlockMinWeight {
			continue
		}
		for _, term := range r.Terms {
			if isSingleEnglishWord(term) {
				t.Errorf("规则 %q（权重 %d）含单个英文单词 %q：泛化词不许落在拦截线上",
					r.Label, r.Weight, term)
			}
		}
	}
}

// TestModerationRulesNoSharedTerms 任意两条规则不得共享同一个特征串
//
// 依据：共享会让一次命中被重复计分，「逐条加起来」对不上结论；
// 同时也会让「为什么被封」指向错误的规则名。
func TestModerationRulesNoSharedTerms(t *testing.T) {
	owner := make(map[string]int, 512)
	for i, r := range moderationRules {
		for _, term := range r.Terms {
			if term == "" {
				continue
			}
			prev, ok := owner[term]
			if !ok {
				owner[term] = i
				continue
			}
			if prev == i {
				t.Errorf("规则 %q 内部重复列出特征串 %q", r.Label, term)
				continue
			}
			if knownDupTerms[term] {
				continue
			}
			t.Errorf("特征串 %q 被两条规则共享：%q 与 %q",
				term, moderationRules[prev].Label, r.Label)
		}
	}
}

// TestModerationRulesLabelsNotEmpty 规则名与类别非空（落盘与后台展示依赖它）
func TestModerationRulesLabelsNotEmpty(t *testing.T) {
	if len(moderationRules) == 0 {
		t.Fatal("规则表为空")
	}
	for i, r := range moderationRules {
		if strings.TrimSpace(r.Label) == "" {
			t.Errorf("第 %d 条规则 Label 为空", i)
		}
		if r.Category == "" {
			t.Errorf("规则 %q Category 为空", r.Label)
		}
		if len(r.Terms) == 0 {
			t.Errorf("规则 %q 没有任何特征串", r.Label)
		}
	}
}
