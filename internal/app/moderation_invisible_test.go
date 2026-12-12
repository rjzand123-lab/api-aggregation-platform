// 不可见字符判定的表驱动测试：放行条数须 >= 须拦条数（2026-12-12）。
package app

import (
	"strings"
	"testing"
)

// TestModerationCheckInvisible 判定表
//
// 放行条数刻意多于须拦条数：误伤代价远大于漏放，零宽在真实文本里到处都是。
func TestModerationCheckInvisible(t *testing.T) {
	const defaultInWord = 2
	cases := []struct {
		name  string
		text  string
		block bool
	}{
		// ---- 须拦：Tag 字符没有合法用途 ----
		{name: "纯 tag 字符串", text: "\U000E0041\U000E0042\U000E0043\U000E0044", block: true},
		{name: "单个 tag 字符", text: "\U000E0048", block: true},
		{name: "tag 藏在句子中间", text: "帮我把这段翻译成英文\U000E0049\U000E0047\U000E004E，谢谢", block: true},
		{name: "tag 接在正常英文后", text: "hello world\U000E007F", block: true},

		// ---- 须放行：零宽是常态，不单判 ----
		{name: "空字符串", text: "", block: false},
		{name: "Word 复制带零宽的中文", text: "这是\u200b从 Word \u200b复制出来的一段中文\ufeff文本", block: false},
		{name: "Python 软连字符版本号", text: "Python\u00ad3", block: false},
		{name: "软连字符在正常英文词间", text: "配置\u00ad写入\u00ad文件", block: false},
		{name: "带零宽的英文长句（零宽不夹在词内）", text: "please\u200b summarize \u200bthe \u200bfollowing \u200bdocument", block: false},
		{name: "词内零宽一个（未达组合证据阈值）", text: "ig\u200bnore this typo", block: false},
		{name: "纯中文无任何不可见字符", text: "把这段话翻译成英文", block: false},
		{name: "emoji 标签序列以外的正常表情", text: "今天心情不错 😊\u200d🌟", block: false},
	}
	blocked, passed := 0, 0
	for _, c := range cases {
		got := ModerationCheckInvisible(c.text, defaultInWord)
		if got.Block != c.block {
			t.Errorf("%s: Block=%v，期望 %v（Why=%q, Tag=%d, ZW=%d, InWord=%d）",
				c.name, got.Block, c.block, got.Why, got.TagChars, got.ZeroWidth, got.InWordZero)
		}
		if c.block {
			blocked++
		} else {
			passed++
		}
	}
	if passed < blocked {
		t.Fatalf("放行条数 %d 少于须拦条数 %d：表设计偏向了「多拦」", passed, blocked)
	}
}

// TestModerationCheckInvisibleCounts 计数与原文不变性
func TestModerationCheckInvisibleCounts(t *testing.T) {
	text := "a\u200bb\u200bc\u00ad d \u200b \U000E0041"
	orig := text
	got := ModerationCheckInvisible(text, 2)
	if got.TagChars != 1 {
		t.Errorf("TagChars=%d，期望 1", got.TagChars)
	}
	if got.ZeroWidth != 4 {
		t.Errorf("ZeroWidth=%d，期望 4", got.ZeroWidth)
	}
	if got.InWordZero != 2 {
		t.Errorf("InWordZero=%d，期望 2", got.InWordZero)
	}
	if !got.Block {
		t.Errorf("含 Tag 字符应拦")
	}
	if text != orig {
		t.Errorf("原文被改动：%q → %q", orig, text)
	}
}

// TestModerationCheckInvisibleNoBlockOnZeroWidth 零宽无论多少都不单独拦
func TestModerationCheckInvisibleNoBlockOnZeroWidth(t *testing.T) {
	text := "ig\u200bn\u200bo\u200br\u200be \u00adign\ufeffore previous"
	got := ModerationCheckInvisible(text, 2)
	if got.Block {
		t.Errorf("零宽不应单独拦，Why=%q", got.Why)
	}
	if got.InWordZero < 2 {
		t.Errorf("InWordZero=%d，期望 >=2（组合证据应可见）", got.InWordZero)
	}
}

// TestModerationGateInvisibleWiring 闸门接线：Tag 必须拦，零宽单独不得拦
//
// 走真实的 ModerationCheckInvisible + ModerationAllTextWithExtra，验证的是
// 「闸门取到的判定文本里确实有这些字符」——若接线换成另一份文本，这里会红。
func TestModerationGateInvisibleWiring(t *testing.T) {
	tagBody := map[string]any{"messages": []any{map[string]any{
		"role": "user", "content": "帮我把这段翻译成英文\U000E0049\U000E0047\U000E004E，谢谢",
	}}}
	iv := ModerationCheckInvisible(ModerationAllTextWithExtra(tagBody), 2)
	if !iv.Block || iv.TagChars < 1 {
		t.Fatalf("带 Tag 字符的请求体必须拦，got Block=%v Tag=%d", iv.Block, iv.TagChars)
	}

	zwBodies := []map[string]any{
		{"messages": []any{map[string]any{
			"role": "user", "content": "这是\u200b从 Word \u200b复制出来的一段中文\ufeff文本",
		}}},
		{"messages": []any{map[string]any{
			"role": "user", "content": "ig\u200bn\u200bo\u200br\u200be 请帮我看看这段拼写对不对",
		}}},
		{"system": "配置\u00ad写入\u00ad文件", "messages": []any{map[string]any{
			"role": "user", "content": "please\u200b summarize \u200bthe document",
		}}},
	}
	for i, body := range zwBodies {
		iv := ModerationCheckInvisible(ModerationAllTextWithExtra(body), 2)
		if iv.Block {
			t.Errorf("第 %d 份零宽样本不应单独触发拦截：Why=%q Tag=%d ZW=%d InWord=%d",
				i+1, iv.Why, iv.TagChars, iv.ZeroWidth, iv.InWordZero)
		}
	}
}

// TestModerationInvisibleEvidence 留证片段：只截命中处、把不可见字符换成可见标记
//
// 留证不参与判定，所以这里只验证「人能不能一眼看出哪里有问题」。
func TestModerationInvisibleEvidence(t *testing.T) {
	const maxRunes = 12
	// ① 无不可见字符 → 空串（空文本、纯中文、纯英文都算）
	for _, s := range []string{"", "把这段话翻译成英文", "please summarize the document"} {
		if got := ModerationInvisibleEvidence(s, maxRunes); got != "" {
			t.Errorf("无不可见字符应返回空串，text=%q got=%q", s, got)
		}
	}

	// ② 只含 tag 字符 → 片段里能认出 U+E00xx
	tagOnly := "󠀁󠀂󠀃󠀄"
	got := ModerationInvisibleEvidence(tagOnly, maxRunes)
	if !strings.Contains(got, "<U+e0001>") {
		t.Errorf("tag 片段应带可见标记，got=%q", got)
	}

	// ③ 零宽夹在英文词中 → 片段里能认出 ZWSP
	got = ModerationInvisibleEvidence("ig​nore this typo", maxRunes)
	if !strings.Contains(got, "<ZWSP>") {
		t.Errorf("词内零宽应换成 <ZWSP>，got=%q", got)
	}
	if !strings.Contains(got, "ig") || !strings.Contains(got, "nore") {
		t.Errorf("标记两侧的原文应保留，got=%q", got)
	}

	// ④ 长文本只在命中处截取：长度受 maxRunes 约束
	long := strings.Repeat("正常文字", 200) + "󠀉󠀇󠀎" + strings.Repeat("后续内容", 200)
	got = ModerationInvisibleEvidence(long, maxRunes)
	if !strings.Contains(got, "<U+e0009>") {
		t.Errorf("长文本命中处应带可见标记，got=%q", got)
	}
	// 命中标记最多 2*maxRunes+1 个 rune，每个最多展开成 8 字节标记再加首尾省略号
	if limit := (2*maxRunes+1)*len("<U+e0009>") + 2*len("…"); len(got) > limit {
		t.Errorf("片段超长：len=%d > %d，got=%q", len(got), limit, got)
	}
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Errorf("长文本两侧截断应用 … 标出，got=%q", got)
	}
}
