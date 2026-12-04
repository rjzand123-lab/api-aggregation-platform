// 通用数字工具（从 billing_part3.go 拆出）。
//
// 拆分理由：billing_part3.go 的职责是「余额门」，而下面这些函数是
// 与计费无关的通用数值处理——宽松浮点解析、取大取小、定点格式化。
// 它们被计费、展示、审计多处复用，留在余额门文件里会让那个文件
// 逼近 200 行目标线，也让人误以为「格式化金额」是余额门的一部分。
//
// 为什么不用 strconv/fmt 的标准实现：
//   - 项目从 PHP 迁移而来，round / number_format 的边界行为（负数、
//     半值进位、无千分位）已由现有调用点与测试锁定，换实现会改变
//     已发布的账单文案；
//   - mydb 返回的数值经 Redis/JSON 往返后可能是 float64/int64/string/
//     []byte 四种形态（见 README 的「JSON 缓存的数值类型」陷阱），
//     floatOf 就是为统一这四种而存在，标准库没有等价物。
package app

import (
	"math"
	"strings"
)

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
