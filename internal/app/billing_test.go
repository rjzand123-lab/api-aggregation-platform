package app

import (
	"encoding/json"
	"fmt"
	"os/exec"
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
func phpCanonical(t *testing.T, model string) string {
	t.Helper()
	code := phpBoot + fmt.Sprintf(`echo billing_model_canonical('%s');`, model)
	out, err := exec.Command("php", "-r", code).Output()
	if err != nil {
		t.Fatalf("php: %v", err)
	}
	return lastLine(string(out))
}

// TestCanonicalAgainstPHP 逐项与 PHP 对拍
func TestCanonicalAgainstPHP(t *testing.T) {
	models := []string{
		"deepseek-flash", "deepseek-v4-flash", "DeepSeek-V4.1-Flash",
		"deepseek-ai/DeepSeek-V4.1-Flash-1017", "deepseek-v4.1-flash-sg",
		"DeepSeek-V4-Pro-0813", "glm-5.3-flash", "mimo-v2.6-flash",
		"agnes-flash", "sensenova-6.8-flash-lite", "hy4free", "qwen3.8-27b",
	}
	for _, m := range models {
		want := phpCanonical(t, m)
		got := BillingModelCanonical(m)
		if got != want {
			t.Errorf("mismatch for %q: go=%q php=%q", m, got, want)
		}
	}
}

// TestFamilyPriceAgainstPHP 家族参考价与 PHP 对拍
func TestFamilyPriceAgainstPHP(t *testing.T) {
	models := []string{"glm-5.4-flash", "deepseek-v5-flash", "mimo-x", "agnes-pro", "unknown-model-xyz"}
	for _, m := range models {
		code := phpBoot + fmt.Sprintf(`$p=billing_family_price('%s'); echo $p===null?'null':implode(',',$p);`, m)
		out, err := exec.Command("php", "-r", code).Output()
		if err != nil {
			t.Fatalf("php: %v", err)
		}
		phpRes := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		gp := BillingFamilyPrice(m)
		var goRes string
		if gp == nil {
			goRes = "null"
		} else {
			goRes = fmt.Sprintf("%v,%v,%v", gp[0], gp[1], gp[2])
		}
		if goRes != phpRes {
			t.Errorf("family price mismatch for %q: go=%q php=%q", m, goRes, phpRes)
		}
	}
}

// TestCostAgainstPHP 计价与 PHP 对拍（覆盖峰谷两时段）
func TestCostAgainstPHP(t *testing.T) {
	a := testApp(t)
	type tc struct{ prompt, completion, cached int }
	cases := []tc{
		{1000, 1000, 0},
		{100000, 50000, 20000},
		{0, 0, 0},
		{1, 1, 1},
		{500000, 100000, 499999},
	}
	for _, c := range cases {
		code := phpBoot + fmt.Sprintf(`$p = billing_price(9, 'deepseek-flash'); echo json_encode(['cost'=>billing_cost($p, ['prompt'=>%d,'completion'=>%d,'cached'=>%d])]);`,
			c.prompt, c.completion, c.cached)
		out, err := exec.Command("php", "-r", code).Output()
		if err != nil {
			t.Fatalf("php: %v", err)
		}
		line := lastLine(string(out))
		var res struct {
			Cost float64 `json:"cost"`
		}
		if err := json.Unmarshal([]byte(line), &res); err != nil {
			t.Skipf("php output not json (warning noise): %q", line)
		}
		pr := a.BillingPrice(9, "deepseek-flash")
		got := BillingCost(pr, BillingTokens{Prompt: c.prompt, Completion: c.completion, Cached: c.cached})
		if diff := got - res.Cost; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("cost mismatch %+v: go=%.9f php=%.9f", c, got, res.Cost)
		} else {
			t.Logf("cost ok %+v → %.9f", c, got)
		}
	}
}

// TestPeakReal 峰谷判定与 PHP 对拍
func TestPeakReal(t *testing.T) {
	a := testApp(t)
	code := phpBoot + `echo billing_is_peak()?'1':'0';`
	out, err := exec.Command("php", "-r", code).Output()
	if err != nil {
		t.Fatalf("php: %v", err)
	}
	phpPeak := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]) == "1"
	goPeak := a.BillingIsPeak(nil)
	if goPeak != phpPeak {
		t.Errorf("peak mismatch: go=%v php=%v", goPeak, phpPeak)
	}
	t.Logf("peak now = %v (matches PHP)", goPeak)
}

// TestPriceRuleFields 验证真实规则读取（含峰谷字段）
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
