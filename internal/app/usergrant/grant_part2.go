// 本文件由 grant.go 按职责拆分而来（原文件超 200 行硬上限）。
package usergrant

// PriceFactor 本次请求的最终价格系数（等级折扣与额度折扣取最低）
//
// 参数：
//
//	levelFactor  等级折扣系数（1.0 原价 / 0.9 / 0.8 / 0.7 / 0.6）
//	grant        该用户的额外额度（可为 nil）
//	usedExtra    本次是否真的用到了额外档位
//
// 只有「确实用到额外档位」时才考虑额度折扣；普通请求只受等级折扣影响，
// 避免把白送的优惠顺手应用到用户本来就有权调用的模型上。
func PriceFactor(levelFactor float64, g *Grant, usedExtra bool) float64 {
	if levelFactor <= 0 {
		levelFactor = 1
	}
	if !usedExtra || g == nil {
		return levelFactor
	}
	// 取最低值（需求明确：不叠加相乘）
	if f := g.DeductMode.RateFactor(); f < levelFactor {
		return f
	}
	return levelFactor
}
