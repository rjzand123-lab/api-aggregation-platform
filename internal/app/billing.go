// 计费：模型名归一、费率匹配、峰谷、家族参考价、按 token 计价、余额门。
//
// 严格对齐 PHP 的 common/billing*.php：
//   - 单价口径统一「元 / 每百万 token」，除数必须引用 BillingTokensPerUnit 常量
//   - 规则匹配优先级：源+精确(3) > 全站+精确(2) > 源+通配(1) > 全站+通配(0)
//   - 命中通配规则时用家族参考价覆盖
//   - 谷时优先取 *_price_offpeak，为 NULL 则回落峰时价
package app

import (
	"regexp"
	"strings"
	"time"
)

// BillingTokensPerUnit 单价计价分母（元 / 每百万 token）。
// 禁止在别处写字面量 1000/1000000 做除数——统一引用本常量。
const BillingTokensPerUnit = 1000000

// PriceRule 匹配到的费率
type PriceRule struct {
	Model        string
	Input        float64
	Output       float64
	Cached       float64
	AutoFamily  bool
	FamilyNote  string
	OffpeakUsed bool

	// 峰谷缓存用字段：缓存里存「高峰基准价」，每次读取时按当前时刻重新套用。
	//
	// 为什么需要这些：BillingPrice 现在有 2 秒缓存，而高峰/空闲是整点切换的
	// 事件——若在 11:59:59 缓存了高峰价，12:00:01 命中缓存会继续按高峰计费。
	// 因此缓存里保存两套价，由 applyOffpeakIfNeeded 现场选。
	PeakInput     float64
	PeakOutput    float64
	PeakCached    float64
	OffpeakInput  float64
	OffpeakOutput float64
	OffpeakCached float64
	// HasOffpeak 该规则是否配了谷价（未配则全天同价）
	HasOffpeak bool
}

// BillingEnforced 余额拦截开关（0=只记账不拦截，1=余额不足直接拒）
func (a *App) BillingEnforced() bool {
	return a.SettingGet("billing_enforce", "0") == "1"
}

// BillingUserID 密钥绑定的用户 ID；未绑定（超级密钥）返回 0
func BillingUserID(c *Client) int {
	if c == nil || c.UserID == nil {
		return 0
	}
	return *c.UserID
}

// FmtMoney 金额格式（dec 位小数，无千分位）
func FmtMoney(v float64, dec int) string {
	if dec == 2 {
		return trimFloat(strconvFormat(v, 2))
	}
	return trimFloat(strconvFormat(v, dec))
}

func strconvFormat(v float64, dec int) string {
	return formatFloatFixed(v, dec)
}

func trimFloat(s string) string { return s }

// ---------------------------------------------------------------- 峰谷

// billingPeakHours 高峰时段（北京时间，含左不含右）
var billingPeakHours = [][2]int{{9, 12}, {14, 18}}

// BillingHolidays 法定节假日表（YYYY-MM-DD），逗号分隔，进程内缓存
func (a *App) BillingHolidays() map[string]bool {
	if v, ok := a.l1.get("billing_holidays"); ok {
		if m, ok := v.(map[string]bool); ok {
			return m
		}
	}
	set := map[string]bool{}
	raw := a.SettingGet("billing_holidays", "")
	if raw != "" {
		for _, d := range splitAny(raw, " \t\r\n,，") {
			if validDate(d) {
				set[d] = true
			}
		}
	}
	a.l1.set("billing_holidays", set, 60*time.Second)
	return set
}

// BillingIsPeak 给定时刻是否高峰时段
func (a *App) BillingIsPeak(ts *time.Time) bool {
	var t time.Time
	if ts == nil {
		t = time.Now()
	} else {
		t = *ts
	}
	t = t.In(a.locOrUTC())
	dow := int(t.Weekday()) // 0=周日
	if dow == 0 || dow == 6 {
		return false // 周末全天空闲
	}
	if a.BillingHolidays()[t.Format("2006-01-02")] {
		return false
	}
	hm := t.Hour()*60 + t.Minute()
	for _, r := range billingPeakHours {
		if hm >= r[0]*60 && hm < r[1]*60 {
			return true
		}
	}
	return false
}

// validDate 严格校验 YYYY-MM-DD
func validDate(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	for i, c := range s {
		if i == 4 || i == 7 {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// splitAny 按任意分隔符切分（对应 PHP 的 preg_split）
func splitAny(s, seps string) []string {
	isSep := func(c rune) bool {
		for _, r := range seps {
			if c == r {
				return true
			}
		}
		return false
	}
	var out []string
	var cur strings.Builder
	for _, r := range s {
		if isSep(r) {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// ---------------------------------------------------------------- 模型名归一

const (
	canonFlash = "deepseek-flash"
	canonPro   = "deepseek-v4-pro"
)

var (
	reCanonFlash = regexp.MustCompile(`^deepseek-(?:v4(?:\.\d+)?-)?flash(?:-[a-z0-9][a-z0-9.\-]*)?$`)
	reCanonPro   = regexp.MustCompile(`^deepseek-(?:v4(?:\.\d+)?-)?pro(?:-[a-z0-9][a-z0-9.\-]*)?$`)
)