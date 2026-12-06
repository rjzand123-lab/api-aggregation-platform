// 商品库存的原子操作：扣减、归还、补货。
//
// 三个函数共用一个不变式：**影响行数才是判据，返回值不是**。
// 这里每个函数都把 DB 返回的 affected 原样交出去，让调用方自己判断，
// 而不是内部吞掉失败再返回一个 bool——「扣了 0 行」在业务上可能是
// 「售罄」，也可能是「商品被删了」，两者的用户提示完全不同。
package app

import "log"

// ProductTakeStock 下单时原子扣减一份库存
//
// SQL 里的 WHERE stock > 0 是**唯一的并发安全点**：
//
//	请求 A: UPDATE ... WHERE id=7 AND stock > 0  → 行锁，stock 1→0，影响 1 行
//	请求 B: 同一时刻排队等锁 → 拿到锁时 stock 已是 0 → 条件不成立 → 影响 0 行
//
// B 拿到 0 行就说明售罄，必须拒绝下单。若把条件写在应用层（先查再改），
// A 与 B 会同时读到 stock=1，双双通过检查，最终卖出两份。
//
// sold 与 stock 同步 +1：sold 记录「被未支付订单占用的份数」，
// 超时归还要按它减回去（见 ProductReturnStock）。
func (a *App) ProductTakeStock(productID int) (int64, error) {
	if a == nil || a.DB == nil || productID <= 0 {
		return 0, ErrProductGone
	}
	affected, _, err := a.DB.Exec(
		"UPDATE products SET stock = stock - 1, sold = sold + 1 WHERE id = ? AND stock > 0",
		productID)
	return affected, err
}

// ProductReturnStock 归还一份库存（订单超时未付 / 建单失败时回滚）
//
// WHERE sold > 0 是幂等的第二道闸：即使调用方因为重试逻辑重复归还，
// sold 减到 0 之后条件不再成立，库存不会被凭空加出来。
// 但真正的幂等保证在调用方（pay_orders 的状态条件），这里只兜底。
// ProductReleaseOrderStock 按订单归还库存，**每笔订单最多还一次**
//
// 旧实现由调用方各自判断「该不该还」：建单失败还一次、超时关单还一次。
// 两条路径并发时（用户点了续付/取消，恰好这一轮关单任务也扫到同一笔）
// 都会看到 CREATED 已变成终态而各还一次——一份货还成两份，库存虚增，
// 后续就会超卖。
//
// 这里把判据落在订单行上：先用带条件的 UPDATE 把 stock_state 从
// RESERVED 抢成 RELEASED，只有抢到（影响 1 行）的那一方才真正动库存。
// 历史订单（stock_state 为空）同样允许抢一次，因此存量单仍能正常归还。
//
// 返回 true 表示本次真的归还了。
func (a *App) ProductReleaseOrderStock(orderID int, productID int) bool {
	if a == nil || a.DB == nil || orderID <= 0 || productID <= 0 {
		return false
	}
	affected, _, err := a.DB.Exec(
		"UPDATE pay_orders SET stock_state = ? WHERE id = ? AND stock_state <> ?",
		StockStateReleased, orderID, StockStateReleased)
	if err != nil || affected != 1 {
		return false
	}
	if _, rerr := a.ProductReturnStock(productID); rerr != nil {
		// 状态已置为 RELEASED 但库存没还上：把它改回 RESERVED 让下一轮重试，
		// 否则这份货永久锁死且再没有路径会碰它。
		log.Printf("pay: 订单 %d 归还库存失败 product_id=%d: %v", orderID, productID, rerr)
		a.DB.Exec("UPDATE pay_orders SET stock_state = ? WHERE id = ? AND stock_state = ?",
			StockStateReserved, orderID, StockStateReleased)
		return false
	}
	return true
}

func (a *App) ProductReturnStock(productID int) (int64, error) {
	if a == nil || a.DB == nil || productID <= 0 {
		return 0, nil
	}
	affected, _, err := a.DB.Exec(
		"UPDATE products SET stock = stock + 1, sold = sold - 1 WHERE id = ? AND sold > 0",
		productID)
	return affected, err
}

// ProductRestock 补货（管理员手动点「补货」按钮，不是自动补）
//
// 补货只动 stock，不动 sold：sold 是「占用中」的份数，补货与它无关。
// 若这里也加 sold，会让「已售」数字莫名其妙地跳，管理员会以为卖出去了一批。
//
// add 上限在处理器侧夹紧（100000），这里只挡住非正数：
// 负数会变成「偷偷减库存」，而它的入口只有补货按钮，不该出现。
func (a *App) ProductRestock(productID, add int) (int64, error) {
	if a == nil || a.DB == nil || productID <= 0 || add <= 0 {
		return 0, ErrProductBad
	}
	affected, _, err := a.DB.Exec(
		"UPDATE products SET stock = stock + ? WHERE id = ?", add, productID)
	return affected, err
}

// ProductStockAfter 读某商品当前库存（补货后回填列表用）
//
// 补货接口返回新库存，前端可以直接更新那一行而不必整表刷新。
// 读不到返回 0，不返回错误：前端拿到 0 只是显示得保守一点，不值得报错。
func (a *App) ProductStockAfter(productID int) int {
	if a == nil || a.DB == nil || productID <= 0 {
		return 0
	}
	row, err := a.DB.QueryRow("SELECT stock FROM products WHERE id = ? LIMIT 1", productID)
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "stock")
}

// productKindValid 校验商品类型
//
// 类型是发货逻辑的分支依据（见 design 文档「三种商品的发货逻辑」）。
// 允许未知值等于允许「付了钱不知道该给什么」，必须在入口拒绝。
func productKindValid(kind string) bool {
	switch kind {
	case ProductKindTier, ProductKindQuota, ProductKindTopup:
		return true
	}
	return false
}
