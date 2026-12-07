// 退款相关的「分 ↔ 人读文案」换算（从 refund_apply.go 按职责拆出，2026-12-07）。
//
// ## 这里只做文案，绝不做金额计算
//
// 金额的加减乘除、比例折算全部在 refund_calc.go（整数分 + 一次 math.Round），
// 本文件的函数只负责把已经算好的**整数分**排版成人能读的「12.34」。
// 两者分开是刻意的：一旦有人把「÷100 再 ×100」这类往返写进计算路径，
// 分位上的 1 分钱就会在下一次四舍五入里变成另一个数。
//
// ## 为什么不用 strconv 之外的格式化库
//
// 项目零第三方依赖，且 fmt 的 %0.2f 会把 int 转成 float——正是要避免的东西。
package app

// ppmText 百万分比 → 「37.50%」 这类人读文案（不参与计算）
func ppmText(ppm int) string {
	if ppm < 0 {
		ppm = 0
	}
	return Itoa(ppm/10000) + "." + pad2((ppm%10000)/100) + "%"
}

// refundCalcNote 给审核人看的口径说明
func refundCalcNote(ppm int) string {
	return "按额度已用比例折算：已用 " + ppmText(ppm) + "，可退 = 实付 − 已消耗"
}

// pad2 两位数补零（避免为一个补零引入 fmt）
func pad2(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 10 {
		return "0" + Itoa(n)
	}
	return Itoa(n)
}

// fenYuan 分 → 「12.34」（只用于人读的文案，不参与任何计算）
func fenYuan(fen int) string {
	if fen < 0 {
		fen = 0
	}
	return Itoa(fen/100) + "." + pad2(fen%100)
}
