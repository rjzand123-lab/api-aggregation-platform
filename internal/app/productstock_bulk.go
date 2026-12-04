// 商品库存的批量操作：一次性给「所有商品」补货或扣减。
//
// ## 为什么必须放在 app 层，且必须是单条 SQL
//
// 逐个商品循环 UPDATE 有两种失败模式：
//   1. 中途失败 → 前一半改了、后一半没改，货架处于半新半旧的状态，
//      管理员看不出哪几个没改到；
//   2. 每次点击都是一次往返，十几个商品看着快，几百个就是秒级卡顿。
//
// 一条 UPDATE 是**单事务**的：要么全改，要么全不改，不存在中间态。
//
// ## 与单条补货（ProductRestock）的关系
//
// 单条补货是「某件商品到货了，加 N 份」，本文件是「整货架统一调整」。
// 两者都只写 stock，都不碰 sold——sold 是「被未支付订单占用的份数」，
// 补货与它无关；批量扣减更不能动它，否则账面上「已售」会莫名减少。
package app

// ProductRestockAll 给全部商品统一补货（stock += add），返回受影响行数
//
// add 上限与单条补货同一个数（100000，处理器侧校验），理由也一样：
// 补货是整数加法，一次补几十万只可能是手滑或脚本算错了。
func (a *App) ProductRestockAll(add int) (int64, error) {
	if a == nil || a.DB == nil || add <= 0 {
		return 0, ErrProductBad
	}
	affected, _, err := a.DB.Exec("UPDATE products SET stock = stock + ?", add)
	return affected, err
}

// ProductDeductAll 从全部商品统一扣减库存（stock -= sub），返回受影响行数
//
// ## 为什么扣减要夹住下界
//
// 与 ProductTakeStock 不同：下单扣减必须**严格**「库存够才扣」，扣到 0 就
// 售罄；而这里是管理员手工调整，语义是「这批货不卖了，各扣 sub 份」。
// 若某商品库存只有 3 而 sub=10，直接减会得到负数——负库存会让用户端
// 「剩余份数」显示 -7，并且下单时的 WHERE stock > 0 判定还会失效（-7 不
// 大于 0 所以仍然拒单，但数字本身就是错的）。
//
// 所以用 GREATEST(stock - ?, 0) 夹住下界：库存不足的商品直接归零，
// 而不是变成负数。这也是「一键清零」的现成实现——sub 传一个足够大的数即可。
//
// ## 为什么不返回「实际扣了多少」
//
// 单条 SQL 的 affected 是「满足条件的行数」，不是「总共减掉了多少份」。
// 要算出后者得先 SELECT 再 UPDATE，那就有并发窗口了。管理端真正需要的是
// 「还剩多少」，用 ProductStockSum 单独读一次，口径清晰。
func (a *App) ProductDeductAll(sub int) (int64, error) {
	if a == nil || a.DB == nil || sub <= 0 {
		return 0, ErrProductBad
	}
	affected, _, err := a.DB.Exec(
		"UPDATE products SET stock = GREATEST(stock - ?, 0)", sub)
	return affected, err
}

// ProductStockSum 全站剩余库存合计（批量操作后回填统计条用）
//
// 读不到返回 0 不返回错误：统计条显示 0 只是保守，不值得让整个页面报错。
func (a *App) ProductStockSum() int {
	if a == nil || a.DB == nil {
		return 0
	}
	row, err := a.DB.QueryRow("SELECT COALESCE(SUM(stock), 0) AS total FROM products")
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "total")
}
