// 商品的分项额度（2026-12-06）：判定、镜像与校验。
//
// ## 为什么单独一个文件
//
// 分项额度是「发货口径」而不是「货架字段」：它决定用户拿到的包按哪种
// 方式扣减，一旦写错就是**额度掉速数倍**的资损级问题。放在 productwrite.go
// 里会与「名字长度、排序、备注截断」这类纯表单校验混在一起，改一个
// 校验函数时很容易顺手动到分项逻辑而没人注意。
//
// ## 一条不变式
//
//	分项商品（三项非全 0）→ token_limit 必须等于三项之和
//	历史商品（三项全 0）  → token_limit 原样保留，三项不参与发货
//
// 前者由 mirrorTokenLimit 在落库前强制算出，不接受调用方传入的
// token_limit——否则「后台填 2500 万、三项加起来 1800 万」这种组合
// 会让展示与发货各说一套，而用户按展示复算会对不上。
package app

// HasParts 本商品是否走分项口径（三项额度全为 0 = 历史商品）
//
// 判据只看额度不看已用：商品表本来就没有已用列，这里与
// usergrant.Grant.HasParts 保持同一个语义，两处判定必须一致——
// 发货时是原样把三项抄进额度包，判定不一致就会出现「商品是分项、
// 发出去的包被当成历史包」。
func (p Product) HasParts() bool {
	return p.TokensHit > 0 || p.TokensMiss > 0 || p.TokensOut > 0
}

// mirrorTokenLimit 分项商品把三项之和写进 token_limit（镜像）
//
// 为什么由这里强制而不是让表单各填各的：token_limit 有 20+ 处只读
// 调用点（用户端「约合多少 token」、按量对比、密钥封顶、列表展示）。
// 两处各自维护时，只要有一处填错，用户就会看到「页面说 2500 万，
// 发货只给了 1800 万」——而这类偏差不会有任何报错。
//
// 历史商品不动：三项全 0 时 token_limit 是唯一的额度来源，
// 覆盖成 0 等于把包改成不限量。
func (p *Product) mirrorTokenLimit() {
	if p == nil || !p.HasParts() {
		return
	}
	p.TokenLimit = p.TokensHit + p.TokensMiss + p.TokensOut
}

// validateProductParts 分项额度校验（单项与合计都不能越界）
//
// 负数必须拒绝：额度是「给用户多少」，负数会让包一进来就被判用尽
// （见 usergrant/grant_parts.go 为什么 0 也算无额度），用户付了钱
// 立刻不能用的故障比「不限量」更难解释。
//
// 合计上限复用 productTokenMax：它是「手滑多打几个零」的护栏，
// 分项三项各自合规但加起来过亿同样属于手滑。
func validateProductParts(p Product) error {
	for _, v := range []int64{p.TokensHit, p.TokensMiss, p.TokensOut} {
		if v < 0 || v > productTokenMax {
			return ErrProductBad
		}
	}
	if p.TokensHit+p.TokensMiss+p.TokensOut > productTokenMax {
		return ErrProductBad
	}
	return nil
}
