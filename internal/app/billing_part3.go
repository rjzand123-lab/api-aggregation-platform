// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"math"
	"strings"
)

// BillingGate 请求前余额门。返回 nil 放行，否则返回错误描述。
//
// 两道门**必须互相独立**（2026-11-29 修复）：
//
//	① 密钥级消费封顶 quota_limit —— 密钥自己的属性
//	② 用户余额不足拦截        —— 由 billing_enforce 开关控制
//
// 历史缺陷：旧实现把 ① 写在 ② 的短路判断之后
//
//	if !a.BillingEnforced() || BillingUserID(c) <= 0 { return nil }
//	... 余额检查 ...
//	... quota_limit 检查 ...
//
// 于是管理员为了「让欠费用户继续用」关掉 billing_enforce=0 时，
// 所有密钥的消费封顶也一起失效 —— 用户可以无限花钱，这正是本次修复的缺陷。
//
// 关于 BillingUserID(c) <= 0（超级密钥未绑定用户）：quota_limit 存在
// client_keys 上，是**密钥级**属性，与「这个密钥属于哪个用户」无关；
// 超级密钥同样可能被管理员设了封顶，所以它也必须受 ① 约束，
// 不能因为「未绑定用户」就跳过封顶检查。
func (a *App) BillingGate(c *Client) *GateError {
	if c == nil {
		return nil
	}
	// ① 密钥级消费封顶：不受 billing_enforce 与用户绑定状态影响
	limit := floatOf(c.Key, "quota_limit")
	if limit > 0 && floatOf(c.Key, "quota_used") >= limit {
		return &GateError{
			Code:    403,
			Type:    "quota_exceeded",
			Message: "本密钥累计消费已达上限 " + FmtMoney(limit, 4) + " 元，如需继续请联系管理员调整",
		}
	}
	// ② 用户余额不足拦截：开关关闭或超级密钥（未绑定用户）时放行
	if !a.BillingEnforced() || BillingUserID(c) <= 0 {
		return nil
	}
	balance := floatOf(c.User, "balance")
	if balance <= 0 {
		return &GateError{
			Code:    402,
			Type:    "insufficient_user_quota",
			Message: "余额不足，请充值后再试（当前 " + FmtMoney(balance, 4) + " 元）",
		}
	}
	return nil
}

// GateError 余额门拒绝
type GateError struct {
	Code    int
	Type    string
	Message string
}

func floatOf(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		return parseFloatLoose(x)
	case []byte:
		return parseFloatLoose(string(x))
	}
	return 0
}

// parseFloatLoose 宽松浮点解析（十进制字符串，允许负号与小数点）
func parseFloatLoose(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	neg := false
	i := 0
	if s[0] == '-' {
		neg = true
		i++
	} else if s[0] == '+' {
		i++
	}
	var intPart, fracPart float64
	div := 1.0
	seenDot := false
	for ; i < len(s); i++ {
		c := s[i]
		if c == '.' && !seenDot {
			seenDot = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		if seenDot {
			div *= 10
			fracPart += float64(c-'0') / div
		} else {
			intPart = intPart*10 + float64(c-'0')
		}
	}
	v := intPart + fracPart
	if neg {
		v = -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// roundTo 四舍五入到指定小数位（对应 PHP round）
func roundTo(v float64, dec int) float64 {
	p := math.Pow(10, float64(dec))
	return math.Round(v*p) / p
}

// formatFloatFixed 定点格式化（对应 PHP number_format 无千分位）
func formatFloatFixed(v float64, dec int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	p := math.Pow(10, float64(dec))
	r := math.Round(v * p)
	intPart := math.Floor(r / p)
	frac := r - intPart*p
	s := formatInt(int64(intPart))
	if dec > 0 {
		fs := formatInt(int64(frac))
		for len(fs) < dec {
			fs = "0" + fs
		}
		s += "." + fs
	}
	if neg && (intPart != 0 || frac != 0) {
		s = "-" + s
	}
	return s
}

func formatInt(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
