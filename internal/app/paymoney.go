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
//
// ## 必须先 In(loc) 再格式化（2026-12-03 修）
//
// t.Format 直接丢掉时区偏移，输出的是「报文里写的那个墙上时间」。平台给的
// 是 +08:00 时恰好等于本站本地时间，看着没问题；但一旦平台改发 UTC（Z 或
// +00:00），同一个 Format 会把 UTC 的 12:00 存成 12:00，而库里 NOW() 是
// 本地 20:00 —— 这笔单会被判定「已过期」，用户拿着还能付的二维码却始终
// 被 productexpire 关掉。显式 In(loc) 让两种偏移都落到同一套本地时间上。
//
// loc 为空时退回 UTC（与 App.Now 的兜底一致）：单测与安装向导早期没有时区。
func payExpireValue(s string, loc *time.Location) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	t, ok := parsePayTime(s)
	if !ok {
		return nil
	}
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04:05")
}

// parsePayTime 解析平台返回的过期时间，容忍几种常见写法（2026-12-05）
//
// 为什么不能只认 RFC3339：解析失败会返回 nil，而调用方拿 nil 写库就是
// expire_at=NULL —— 那笔单从此永不关闭、库存永久锁死。平台换个格式
// （Go 的 time.Time 直接 JSON 序列化是 RFC3339，但 PHP 侧常给
// "Y-m-d H:i:s"，也有给 Unix 时间戳的）就会踩中。
//
// 兼容顺序：RFC3339 → 常见日期时间格式 → Unix 时间戳（纯数字）。
// 都不匹配才返回 false，让调用方保留本地兜底值而不是清空。
func parsePayTime(s string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	// 无时区信息的墙上时间：按站点本地时区解释（与库里的 NOW() 同口径）。
	// 不按 UTC 解释，否则会整体偏 8 小时，把还能付的单判成已过期。
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
	} {
		if t, err := time.ParseInLocation(layout, s, payLocalLoc()); err == nil {
			return t, true
		}
	}
	// 纯数字按 Unix 时间戳（秒）。平台若给毫秒（13 位）会在这里被识别出来：
	// 除以 1000 再解析，避免把 1.7e12 当成「5 万年后」这种荒谬时间。
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		if n > 1e12 {
			n /= 1000
		}
		return time.Unix(n, 0), true
	}
	return time.Time{}, false
}

// payLocalLoc 站点本地时区（解析无时区时间用）
//
// 不复用 App 上的 loc：本文件是纯函数区，不持有 App 实例。
// 读不到时区数据时退回 UTC —— 与 App.locOrUTC 的兜底口径一致。
func payLocalLoc() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.UTC
}
