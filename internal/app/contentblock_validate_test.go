// 正文形态校验的测试（2026-12-06 事故后补）。
//
// 事故：body 只有一个字符 "b" 的测试写入进了 page:index.html，
// 读路径「非空就输出」，首页就只剩一个 b。这里锁住写入口的拦截。
package app

import "testing"

func TestValidateContentBody(t *testing.T) {
	page := "<html><body><h1>标题</h1><p>正文</p></body></html>"
	cases := []struct {
		name    string
		body    string
		format  string
		wantErr bool
	}{
		{"正常页面", page, ContentFormatHTML, false},
		{"事故现场的单字符", "b", ContentFormatHTML, true},
		{"空白", "   \n\t ", ContentFormatHTML, true},
		{"空串", "", ContentFormatHTML, true},
		{"够长但没有标签", "这是一段纯文字，没有任何标签", ContentFormatHTML, true},
		{"纯文字格式不要求标签", "这是一段纯文字", ContentFormatText, false},
		{"纯文字格式仍拒绝空白", "  ", ContentFormatText, true},
		{"数学小于号不算标签", "a < b 且 c > d 的比较结果", ContentFormatHTML, true},
		{"片段也放行", "<p>只改一段</p>", ContentFormatHTML, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateContentBody("page:index.html", c.body, c.format)
			if c.wantErr && err == nil {
				t.Fatalf("应当拒绝，实际通过：%q", c.body)
			}
			if !c.wantErr && err != nil {
				t.Fatalf("应当放行，实际拒绝：%v（%q）", err, c.body)
			}
		})
	}
}

// TestValidateContentBodyRejectsTinyTaggedFragment 有标签但极短的碎片也要拒
//
// 只查「有没有标签」挡不住 "<b>" 这种 3 字符的垃圾，长度下限补的就是这个洞。
func TestValidateContentBodyRejectsTinyTaggedFragment(t *testing.T) {
	if err := validateContentBody("page:index.html", "<br/>", ContentFormatHTML); err == nil {
		t.Fatal("极短碎片应当被拒绝")
	}
}

// TestValidateContentBodyKeepsNormalEdits 正常编辑不能被误伤
//
// 校验太严会让管理员改一句话都存不进去，那是比事故更糟的日常故障。
func TestValidateContentBodyKeepsNormalEdits(t *testing.T) {
	// 注意这里刻意不放 "<br/>" 这种 5 字符的碎片：
	// 一个页面的正文不可能是 5 个字符，拒绝它是对的（见下一条测试）。
	for _, body := range []string{
		"<div class=\"card\"><p>改一句话</p></div>",
		"<p>好</p>",
		"<h2>常见问题</h2><p>答案。</p>",
	} {
		if err := validateContentBody("page:x.html", body, ContentFormatHTML); err != nil {
			t.Fatalf("正常编辑被拒：%v（%q）", err, body)
		}
	}
}
