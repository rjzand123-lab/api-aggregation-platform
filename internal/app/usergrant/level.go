// 等级折扣系数（与额外额度包解耦，单独成文件便于调整）。
//
// 需求（2026-11-24）：初级用户原价，等级越高越便宜：
//
//	初级(0) 1.0 原价
//	中级(1) 0.9
//	高级(2) 0.8
//	最高(3) 0.7
//
// 2026-11-27 等级压缩为四级：原五级「初级/中级/高级/赞助/特权」去掉
// 「赞助」空档（它只影响折扣、无独立权限），「特权」改为独立 flag
// users.is_contributor（贡献者），不再占等级位。折扣表相应从 5 项减为 4 项。
//
// 作用范围（需求指定）：**仅对超出自身等级的调用生效**。
// 普通请求（调用自己档位范围内的模型）不受等级折扣影响，按原价结算。
// 这样「打折」是对「买不到的东西」的补偿，而不是全站普降。
package usergrant

// levelFactors 等级 → 价格系数（索引即 level，越界回落到 1.0）
//
// **2026-11-27 全部改为 1.0：等级折扣体系已废弃。**
//
// 历史（2026-11-24 的口径）：初级原价、中级 9 折、高级 8 折、最高 7 折，
// 设计意图是「等级越高，调用低一档的模型越便宜」。
//
// 现行口径（2026-11-27 转变）：**不再用等级给优惠，改为越档加价**——
// 任何等级都能调任意档位，只是超出自身等级的调用按跨档数加价
// （跨 1 档 ×1.3、跨 2 档 ×1.6、跨 3 档 ×2.0，见 app/crosstier.go）。
// 于是「不跨档 = 原价」成为唯一正确的基准，等级折扣必须归零，
// 否则会出现「中级用户调自己档位反而 9 折」这种与需求相反的结果。
//
// 保留数组与函数签名：PriceFactor 的额度包取最低逻辑仍在用它做上界，
// 签名一变会牵连计费链路多处。
//
// 顺序必须与 app.LevelName 一致：0 初级 / 1 中级 / 2 高级 / 3 最高。
var levelFactors = []float64{1.0, 1.0, 1.0, 1.0}

// LevelFactor 某等级的扣费系数
//
// 负数或越界的等级一律按原价（1.0）：宁可少打折也不能给出意外折扣，
// 因为折扣是直接减钱，出错方向必须是「多收」而不是「少收」。
func LevelFactor(level int) float64 {
	if level < 0 || level >= len(levelFactors) {
		return 1.0
	}
	return levelFactors[level]
}

// LevelFactorNames 等级折扣的可读说明（供用户端文档展示）
//
// 返回形如 [{"level":0,"name":"初级","factor":1.0}, ...]，由调用方序列化，
// 避免前端硬编码一份会与后端漂移的数值。
func LevelFactorNames(names []string) []map[string]any {
	out := make([]map[string]any, 0, len(levelFactors))
	for i, f := range levelFactors {
		name := ""
		if i < len(names) {
			name = names[i]
		}
		out = append(out, map[string]any{
			"level":  i,
			"name":   name,
			"factor": f,
			// 折扣百分比文案（如 0.8 → "8折"），前端直接展示
			"label": factorLabel(f),
		})
	}
	return out
}

// factorLabel 系数 → 折扣文案（1.0 → "原价"，0.9 → "9折"）
func factorLabel(f float64) string {
	if f >= 1 {
		return "原价"
	}
	// 0.8 → 8折；0.65 这类保留一位小数（"6.5折"）
	v := f * 10
	if v == float64(int(v)) {
		return itoaF(int(v)) + "折"
	}
	return formatF(v) + "折"
}

// itoaF 整数转字符串（避免为此引入 strconv 依赖）
func itoaF(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// formatF 一位小数格式化（如 6.5）
func formatF(v float64) string {
	whole := int(v)
	frac := int((v - float64(whole)) * 10)
	if frac < 0 {
		frac = -frac
	}
	return itoaF(whole) + "." + itoaF(frac)
}
