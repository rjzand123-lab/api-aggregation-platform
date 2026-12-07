// 商品定价与计费的共用小工具（2026-12-08）。
//
// 从 productprice.go 抽出：自定义额度包（plan_custom.go）也要算跨档倍率，
// 而那个文件已经 130 行，再塞一份「跨几档 → 倍率」会让「怎么定价」与
// 「谁在定价」混在一起。倍率表本身仍在 crosstier.go（唯一定义点）。
package app

// CrossTierFactorForProduct 用户档位 → 买某档商品时的跨档倍率
//
// 与 ProductPriceFor / ProductPriceContext.Price 的判据逐字一致：
// 向下或同级购买返回 1.0（不减免也不加价），越界钳到最高一档。
//
// 单独成函数而不是让调用方自己写 span 计算：三处（预设包列表、预设包下单、
// 自定义包报价）各写一遍时，只要有一处忘了钳位，用户就能靠构造档位值
// 拿到 1.0 以下的倍率——那是直接少收钱。
func CrossTierFactorForProduct(userTier, tierMask int) float64 {
	if tierMask == 0 {
		return 1.0
	}
	span := SingleTierOf(tierMask) - userTier
	if span <= 0 {
		return 1.0
	}
	if span >= len(crossTierFactors) {
		span = len(crossTierFactors) - 1
	}
	return crossTierFactors[span]
}
