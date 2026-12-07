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
	"strconv"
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

// Itoa int → 十进制字符串（唯一实现）
//
// 本项目的「整数转字符串」曾散落在 5 处各写一份，行为一致、只是名字不同：
// app 的 itoa / itoaSafe / itoaCheckin / itoaQoder、httpsrv 的 itoa。
// 这里收敛为单一来源，httpsrv 经 app.Itoa 复用。
//
// **保留手写取模循环而不是换成 strconv.Itoa**：两者对 0、负数、普通大数
// 输出完全一致，唯一差别在 math.MinInt（-n 溢出）——手写版会输出一个
// 孤零零的 "-"，strconv 输出完整数字。全部 200+ 个调用点传的都是 id /
// 计数 / 秒数 / token 数，不可能触达该边界；而换实现等于同时改掉 200 个
// 调用点的边界行为，收益为零、风险非零。这里保持原样。
func Itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Itoa64 int64 → 十进制字符串（唯一实现）
//
// 原先 app（strconv.FormatInt）与 httpsrv（手写 buf[24] 循环）各一份，
// 对 0、负数、普通大数输出逐字节相同，唯一差别在 math.MinInt64（手写版
// 取负溢出，输出 "-"）。调用点是 token 额度与已用量，取不到该值。
// 这里采用 app 侧原有的 strconv 实现（它本来就是这个语义的正确版本）。
func Itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// BoolInt 布尔 → 0/1（PHP 侧开关字段一律以整数下发）
func BoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// BoolToIntVal 任意真值 → 0/1（JSON/DB 取值后 bool/float64/int64/string 都可能）
func BoolToIntVal(v any) int {
	switch x := v.(type) {
	case bool:
		if x {
			return 1
		}
	case float64:
		if x != 0 {
			return 1
		}
	case int64:
		if x != 0 {
			return 1
		}
	case string:
		if x == "1" || x == "true" {
			return 1
		}
	}
	return 0
}

// IntPtrOf 从 map 取可空 int（键不存在或为 NULL 时返回 nil）
//
// 用于「未绑定/不限量」这类必须区分 0 与 NULL 的字段：
// 一律返回 0 会让前端把「未设置」显示成 0。
func IntPtrOf(m map[string]any, k string) *int {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	n := intOf(m, k)
	return &n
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

func formatInt(v int64) string { return Itoa64(v) }
