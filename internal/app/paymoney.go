// 支付域的单位换算原语：金额（元 ↔ 分）与时间（RFC3339 → MySQL datetime）。
//
// 为什么单独一个文件：平台在**不同接口上用了不同口径**，而这两种换算一旦
// 各处各写一份，迟早会出现「回调按元比较、查单按分比较」这种只在
// 边界金额上炸的 bug。集中一处 + 独立单测，是这个风险最便宜的解法。
//
//	下单 / 查单 data.amount  → 整数**分**
//	回调报文 amount          → **元**的两位小数字符串（如 "10.00"）
//	下单返回 expire_at       → RFC3339 字符串
package app

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// PayYuanToFen 把「元」字符串（如 "10.00"）换算成整数分
//
// 为什么用字符串解析而不是 float64 乘 100：二进制浮点在金额上不可接受——
// 0.1+0.2 不等于 0.3 是常识，而 "10.005" 这类三位小数乘 100 再四舍五入
// 的结果依赖实现细节。整数运算没有任何歧义。
//
// 小数位超过两位直接拒绝：平台口径是两位小数，出现三位说明对方报文
// 不是我们以为的东西，此时宁可拒绝也不要猜。
func PayYuanToFen(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("金额为空")
	}
	neg := false
	if s[0] == '-' {
		neg = true
		s = s[1:]
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
	}
	if intPart == "" {
		intPart = "0"
	}
	if len(fracPart) > 2 {
		return 0, errors.New("金额小数位过多")
	}
	for len(fracPart) < 2 {
		fracPart += "0"
	}
	yuan, err := strconv.Atoi(intPart)
	if err != nil || yuan < 0 {
		return 0, errors.New("金额格式非法")
	}
	cents, err := strconv.Atoi(fracPart)
	if err != nil || cents < 0 {
		return 0, errors.New("金额格式非法")
	}
	fen := yuan*100 + cents
	if neg {
		fen = -fen
	}
	return fen, nil
}

// payExpireValue 把平台返回的 RFC3339 过期时间转成 MySQL datetime
//
// 解析失败就写 NULL（不阻断建单）：过期时间只用于前端倒计时与「超时不可付」
// 的提示，真正的过期判定在平台侧。为了它让整笔单子失败是本末倒置。
func payExpireValue(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format("2006-01-02 15:04:05")
	}
	return nil
}
