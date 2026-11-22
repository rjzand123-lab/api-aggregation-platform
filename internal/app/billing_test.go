package app

import (
	"strings"
	"testing"
)

// phpBoot PHP 侧引导：bootstrap 不含计费库，必须额外 require billing.php
const phpBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require '/www/wwwroot/aiapi.yiqit.top/common/billing.php'; `

// TestCanonical 计费键归一：必须与 PHP 完全一致

func TestCanonical(t *testing.T) {
	cases := []struct{ in, want string }{
		{"deepseek-flash", "deepseek-flash"},
		{"deepseek-v4-flash", "deepseek-flash"},
		{"DeepSeek-V4.1-Flash", "deepseek-flash"},
		{"deepseek-ai/DeepSeek-V4.1-Flash-1017", "deepseek-flash"},
		{"deepseek-v4-flash-vision-exp", "deepseek-flash"},
		{"deepseek-v4.1-flash-sg", "deepseek-flash"},
		{"DeepSeek-V4-Pro-0813", "deepseek-v4-pro"},
		{"deepseek-v4-pro", "deepseek-v4-pro"},
		// 别家的 flash 绝不能被并入 DeepSeek 价
		{"glm-5.3-flash", "glm-5.3-flash"},
		{"mimo-v2.6-flash", "mimo-v2.6-flash"},
		{"agnes-flash", "agnes-flash"},
		{"sensenova-6.8-flash-lite", "sensenova-6.8-flash-lite"},
		{"", ""},
	}
	for _, c := range cases {
		if got := BillingModelCanonical(c.in); got != c.want {
			t.Errorf("canonical(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// phpCanonical 用 PHP 作为 oracle 校验归一规则
func TestPriceRuleFields(t *testing.T) {
	a := testApp(t)
	for _, m := range []string{"deepseek-flash", "glm-5.3-flash", "mimo-v2.6-flash"} {
		p := a.BillingPrice(9, m)
		if p == nil {
			t.Logf("%s → 无规则（可能走通配/家族兜底）", m)
			continue
		}
		t.Logf("%s → in=%.4f out=%.4f cached=%.4f autoFamily=%v offpeak=%v",
			m, p.Input, p.Output, p.Cached, p.AutoFamily, p.OffpeakUsed)
		if p.Input < 0 || p.Output < 0 || p.Cached < 0 {
			t.Errorf("negative price for %s", m)
		}
	}
}

// lastLine 取 PHP 输出最后一行（前面可能有 warning 噪声）
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		v := strings.TrimSpace(lines[i])
		if v != "" {
			return v
		}
	}
	return ""
}
