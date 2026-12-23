package app

import "testing"

// TestWorkBuddyNormalizeEffort 档位换名：xhigh 必须变 max，其余一个字节都不改。
func TestWorkBuddyNormalizeEffort(t *testing.T) {
	cases := []struct{ in, want string }{
		{"xhigh", "max"},
		{"XHIGH", "max"},
		{" xhigh ", "max"},
		{"low", "low"},
		{"medium", "medium"},
		{"high", "high"},
		{"max", "max"},
		{"none", "none"},
	}
	for _, c := range cases {
		body := map[string]any{"reasoning_effort": c.in}
		workbuddyNormalizeEffort(body)
		if got := body["reasoning_effort"]; got != c.want {
			t.Errorf("in=%q got=%v want=%q", c.in, got, c.want)
		}
	}
}

// TestWorkBuddyNormalizeEffortNoField 没有该字段时不凭空造一个。
func TestWorkBuddyNormalizeEffortNoField(t *testing.T) {
	body := map[string]any{"model": "deepseek-v4-flash"}
	workbuddyNormalizeEffort(body)
	if _, ok := body["reasoning_effort"]; ok {
		t.Errorf("不该新增 reasoning_effort 字段：%v", body)
	}
}

// TestWorkBuddyNormalizeEffortNonString 非字符串值不动（上游自己会拒）。
func TestWorkBuddyNormalizeEffortNonString(t *testing.T) {
	body := map[string]any{"reasoning_effort": 3}
	workbuddyNormalizeEffort(body)
	if got := body["reasoning_effort"]; got != 3 {
		t.Errorf("非字符串值被改动：%v", got)
	}
}
