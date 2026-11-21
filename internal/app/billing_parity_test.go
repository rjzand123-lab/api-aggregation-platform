package app

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const phpBillingBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/billing.php'; `

// TestBillingPriceParity 费率匹配与 PHP 逐字段一致
func TestBillingPriceParity(t *testing.T) {
	a := testApp(t)
	for _, model := range []string{
		"deepseek-flash", "deepseek-v4-flash", "glm-5.3-flash",
		"mimo-v2.6-flash", "agnes-3.0-flash", "sensenova-6.8-flash-lite",
	} {
		code := phpBillingBoot + fmt.Sprintf(`$p = billing_price(9, '%s');
echo $p === null ? 'null' : $p['input_price'] . ',' . $p['output_price'] . ',' . $p['cached_price'];`, model)
		out, err := exec.Command("php", "-r", code).CombinedOutput()
		if err != nil {
			t.Fatalf("php: %v (%s)", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		phpRes := lines[len(lines)-1]
		if phpRes == "null" {
			if p := a.BillingPrice(9, model); p != nil {
				t.Errorf("%s: PHP 无规则但 Go 有", model)
			}
			continue
		}
		var in, output, cached float64
		fmt.Sscanf(phpRes, "%f,%f,%f", &in, &output, &cached)
		p := a.BillingPrice(9, model)
		if p == nil {
			t.Errorf("%s: Go 无规则但 PHP 有", model)
			continue
		}
		if p.Input != in || p.Output != output || p.Cached != cached {
			t.Errorf("%s 单价不一致:\n go =%v,%v,%v\n php=%v,%v,%v",
				model, p.Input, p.Output, p.Cached, in, output, cached)
		}
	}
}

// TestBillingCostParity 计价与 PHP 逐位一致
func TestBillingCostParity(t *testing.T) {
	a := testApp(t)
	type tc struct{ p, c, ca int }
	cases := []tc{{0, 0, 0}, {1, 1, 1}, {1000, 1000, 0}, {100000, 50000, 20000},
		{500000, 100000, 499999}, {1000000, 1000000, 1000000}}
	for _, c := range cases {
		code := phpBillingBoot + fmt.Sprintf(
			`$p = billing_price(9, 'deepseek-flash');
echo number_format(billing_cost($p, ['prompt'=>%d,'completion'=>%d,'cached'=>%d]), 9, '.', '');`,
			c.p, c.c, c.ca)
		out, err := exec.Command("php", "-r", code).CombinedOutput()
		if err != nil {
			t.Fatalf("php: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		var phpCost float64
		fmt.Sscanf(lines[len(lines)-1], "%f", &phpCost)
		p := a.BillingPrice(9, "deepseek-flash")
		goCost := BillingCost(p, BillingTokens{Prompt: c.p, Completion: c.c, Cached: c.ca})
		if diff := goCost - phpCost; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("tokens %+v: go=%.9f php=%.9f", c, goCost, phpCost)
		}
	}
}

// TestPeakParity 峰谷判定与 PHP 一致（含周末与高峰区间边界）
func TestPeakParity(t *testing.T) {
	a := testApp(t)
	loc := a.Loc()
	moments := []time.Time{
		time.Date(2026, 11, 17, 9, 0, 0, 0, loc),  // 周二 09:00 高峰起点
		time.Date(2026, 11, 17, 11, 59, 0, 0, loc),
		time.Date(2026, 11, 17, 12, 0, 0, 0, loc), // 12:00 高峰结束
		time.Date(2026, 11, 17, 13, 59, 0, 0, loc),
		time.Date(2026, 11, 17, 14, 0, 0, 0, loc), // 14:00 下午高峰起点
		time.Date(2026, 11, 17, 18, 0, 0, 0, loc), // 18:00 结束
		time.Date(2026, 11, 21, 10, 0, 0, 0, loc), // 周六
	}
	for _, m := range moments {
		ts := m.Unix()
		code := phpBillingBoot + fmt.Sprintf(`echo billing_is_peak(%d) ? '1' : '0';`, ts)
		out, err := exec.Command("php", "-r", code).CombinedOutput()
		if err != nil {
			t.Fatalf("php: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		phpPeak := lines[len(lines)-1] == "1"
		goPeak := a.BillingIsPeak(&m)
		if goPeak != phpPeak {
			t.Errorf("%s: go=%v php=%v", m.Format("2006-01-02 15:04"), goPeak, phpPeak)
		}
	}
}
