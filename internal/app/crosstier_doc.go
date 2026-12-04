// 跨档倍率的展示层（从 crosstier.go 拆出）。
//
// 拆分理由：crosstier.go 的职责是「算钱」，本文件是「给人看」。
// 2026-12-04 取消倍率后，展示逻辑与计费逻辑已经彻底解耦——
// 计费恒返回 1.0，而展示仍要生成一张表供用户端文档渲染
// （返回空表会让那个页面出现空白区块）。
//
// 两者混在一个文件里既逼近 200 行目标线，也容易让人误以为
// 「改展示文案会影响计费」。
package app

// CrossTierFactorTable 倍率表的可读说明（供用户端文档展示）
//
// 返回形如 [{"span":0,"factor":1.0,"label":"原价"}, ...]，
// 避免前端硬编码一份会与后端漂移的数值。
func CrossTierFactorTable() []map[string]any {
	out := make([]map[string]any, 0, len(crossTierFactors))
	for span, f := range crossTierFactors {
		out = append(out, map[string]any{
			"span":   span,
			"factor": f,
			"label":  crossTierLabel(f),
		})
	}
	return out
}

// crossTierLabel 倍率 → 可读文案（1.0 → "原价"，2.0 → "×2"）
func crossTierLabel(f float64) string {
	if f <= 1 {
		return "原价"
	}
	// 2.0 → "×2"；1.3 → "×1.3"（保留一位小数，与 factorLabel 的「折」区分开）
	if f == float64(int(f)) {
		return "×" + itoaSafe(int(f))
	}
	return "×" + formatOneDecimal(f)
}

// formatOneDecimal 一位小数格式化（如 1.3）
func formatOneDecimal(v float64) string {
	whole := int(v)
	frac := int((v-float64(whole))*10 + 0.5) // 四舍五入，避免 1.2999 显示成 1.2
	if frac < 0 {
		frac = -frac
	}
	return itoaSafe(whole) + "." + itoaSafe(frac)
}

// itoaSafe 整数转字符串（避免为此引入 strconv 依赖）
func itoaSafe(n int) string {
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
