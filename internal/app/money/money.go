// 金额基础库：µ 元（微元）最小货币单位下的解析、格式化与整数安全运算（p6 §3.1）。
// 全仓金额改用 µ 元：1 元 = 1_000_000 µ，倍率以 millionths（1_000_000 = 1.0）表示；所有乘法在 math/big 上做、统一
// roundHalfUp 四舍五入，避免浮点舍入导致的对账误差与平台舍入差异。精度边界：费率 µ 元/百万 token（可为 0 或正数）；
// tokens 与单价均按最大 1e9 估，乘积 1e18 已逼近 int64 上限——所以乘法一律走 big.Int，结果超出 int64 时返回错误
// 而不是静默截断；MulDiv 同样做范围检查。
package money

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// MicroPerYuan 1 元对应的 µ 元数。
const MicroPerYuan int64 = 1_000_000

// Mill 倍率单位：millionths，1_000_000 表示 1.0 倍。
const Mill int64 = 1_000_000

// microDigits µ 元的小数位数（6 位）。
const microDigits = 6

var (
	// ErrInvalidAmount 金额字符串格式非法（空串、非数字、小数超过 6 位等）。
	ErrInvalidAmount = errors.New("money: 非法金额字符串")
	// ErrInvalidDiv 除数 <= 0。
	ErrInvalidDiv = errors.New("money: 除数必须为正")
	// ErrOverflow 计算结果超出 int64 范围。
	ErrOverflow = errors.New("money: 计算结果超出 int64 范围")
)

// Micro 解析「元」十进制字符串为 µ 元整数。
//
// 规则：可选正负号；整数部分可省略；小数部分最多 6 位（超过 6 位即精度
// 丢失，直接报错而不是四舍五入）；不接受科学计数法、千分位、空格。
// 例："0.000001" → 1，"12.5" → 12500000，"100" → 100000000，"-0.5" → -500000。
func Micro(yuan string) (int64, error) {
	s := strings.TrimSpace(yuan)
	if s == "" {
		return 0, fmt.Errorf("%w: 空字符串", ErrInvalidAmount)
	}
	neg := false
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		neg = true
		s = s[1:]
	}
	if s == "" {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, yuan)
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
	}
	// 整数与小数部分都必须由十进制数字组成（兼容整数部分省略、小数部分省略）。
	if !isDigits(intPart) || !isDigits(fracPart) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, yuan)
	}
	// 整数部分与小数为空（如单独 "."）不是有效数字。
	if intPart == "" && fracPart == "" {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, yuan)
	}
	if len(fracPart) > microDigits {
		return 0, fmt.Errorf("%w: 小数超过 %d 位: %q", ErrInvalidAmount, microDigits, yuan)
	}
	if intPart == "" {
		intPart = "0"
	}
	if fracPart == "" {
		fracPart = "0"
	}
	// 放大到 µ 元：整数部分 * 1e6 + 小数部分补齐到 6 位。
	// 用 big.Int 解析，再统一做 int64 范围检查，避免 ParseInt 出错时
	// 丢失「是格式错还是溢出」的区分。
	u, ok := new(big.Int).SetString(intPart+fracPart+strings.Repeat("0", microDigits-len(fracPart)), 10)
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, yuan)
	}
	if neg {
		u.Neg(u)
	}
	if !u.IsInt64() {
		return 0, fmt.Errorf("%w: %q", ErrOverflow, yuan)
	}
	return u.Int64(), nil
}

// isDigits 判断是否全为 ASCII 数字（空串视为合法，由调用方处理缺省）。
func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// MicroFromFloat64 把 float64 元（旧接口字段，如 users.balance）换算成 µ 元。
//
// 仅用于「不可控旧接口兼容 / 迁移比对」，新代码不要用它做账本运算：
// float 本身已有舍入误差，这里只能四舍五入到 6 位，不能恢复原值缺失的
// 精度。NaN / Inf / 结果超出 int64 范围都返回错误。
func MicroFromFloat64(f float64) (int64, error) {
	if f != f { // NaN
		return 0, fmt.Errorf("%w: NaN", ErrInvalidAmount)
	}
	if f > 1e13 || f < -1e13 { // |f|*1e6 会超出 int64 安全范围
		return 0, fmt.Errorf("%w: %v", ErrOverflow, f)
	}
	// 借十进制字符串做 roundHalfUp：固定 6 位小数，第 7 位参与进位判断。
	s := strconv.FormatFloat(f, 'f', microDigits+1, 64)
	return roundString(s)
}

// roundString 把十进制字符串按 roundHalfUp 取整到 6 位小数并返回 µ 元。
// 允许小数多于 6 位（给 MicroFromFloat64 用），只看第 7 位判断进位。
func roundString(s string) (int64, error) {
	neg := false
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		neg = true
		s = s[1:]
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
	}
	if !isDigits(intPart) || !isDigits(fracPart) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, s)
	}
	if intPart == "" {
		intPart = "0"
	}
	for len(fracPart) < microDigits+1 {
		fracPart += "0"
	}
	u, ok := new(big.Int).SetString(intPart+fracPart[:microDigits], 10)
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, s)
	}
	if fracPart[microDigits] >= '5' {
		u.Add(u, big.NewInt(1))
	}
	if neg {
		u.Neg(u)
	}
	if !u.IsInt64() {
		return 0, fmt.Errorf("%w: %q", ErrOverflow, s)
	}
	return u.Int64(), nil
}

// Format 把 µ 元格式化为固定 6 位小数的字符串（如 123 → "0.000123"）。
// 负号正确：-1 → "-0.000001"。不做千分位分隔。
func Format(u int64) string {
	neg := u < 0
	// 取绝对值时用 uint64 规避 int64 最小值的溢出。
	abs := uint64(u)
	if neg {
		abs = ^uint64(u) + 1
	}
	whole := abs / uint64(MicroPerYuan)
	frac := abs % uint64(MicroPerYuan)
	s := strconv.FormatUint(whole, 10) + "." + fmt.Sprintf("%06d", frac)
	if neg {
		return "-" + s
	}
	return s
}

// MulDiv 计算 roundHalfUp(a * b / div)，div 必须 > 0。
//
// 用 math/big 做乘法与除法，避免 a*b 溢出 int64；结果超出 int64 范围时
// 返回 ErrOverflow。roundHalfUp 对负数同样远离零舍入：-3/2 → -2、3/2 → 2。
func MulDiv(a, b, div int64) (int64, error) {
	if div <= 0 {
		return 0, fmt.Errorf("%w: %d", ErrInvalidDiv, div)
	}
	prod := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	d := big.NewInt(div)
	q, r := new(big.Int).QuoRem(prod, d, new(big.Int))
	// |r|*2 >= d 即进一位（roundHalfUp），负数同样远离零进位。
	twice := new(big.Int).Abs(r)
	twice.Lsh(twice, 1)
	if twice.Cmp(d) >= 0 {
		if prod.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: %s", ErrOverflow, q.String())
	}
	return q.Int64(), nil
}

// MulPercent 按 millionths 倍率缩放并四舍五入：
// roundHalfUp(a * permillion / 1_000_000)。
//
// permillion 约定 1_000_000 = 1.0 倍（如 1.25 倍 → 1_250_000，0.5 倍 → 500_000）。
// 结果超出 int64 时返回错误（与 MulDiv 一致），不 panic、不截断。
func MulPercent(a, permillion int64) (int64, error) {
	return MulDiv(a, permillion, Mill)
}

// PercentOf 取 a 的 pct%（pct 为整数百分比，如 15 表示 15%），四舍五入。
// 内部走 MulDiv/roundHalfUp。
func PercentOf(a, pct int64) (int64, error) {
	return MulDiv(a, pct, 100)
}

// Add 返回 a+b（µ 元相加，溢出返回错误）。
func Add(a, b int64) (int64, error) {
	x := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
	if !x.IsInt64() {
		return 0, fmt.Errorf("%w: %s", ErrOverflow, x.String())
	}
	return x.Int64(), nil
}

// Sub 返回 a-b（µ 元相减，溢出返回错误）。
func Sub(a, b int64) (int64, error) {
	x := new(big.Int).Sub(big.NewInt(a), big.NewInt(b))
	if !x.IsInt64() {
		return 0, fmt.Errorf("%w: %s", ErrOverflow, x.String())
	}
	return x.Int64(), nil
}
