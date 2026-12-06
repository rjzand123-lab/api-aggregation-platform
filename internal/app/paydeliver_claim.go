// 发货权的**认领与租约**：同一笔订单在同一时刻只能有一个执行者。
//
// 从 paydeliver_guard.go 拆出（那个文件超 200 行目标线）。拆分依据是
// 职责：本文件讲「谁有资格发」（订单行上的租约，靠一条条件 UPDATE 实现），
// guard 讲「拿到资格之后按什么顺序落记录、发货」。两者的失败模式不同——
// 认领出错的后果是重复发货，顺序出错的后果是崩溃后重复发货，
// 排查入口完全不同（前者看 pay_orders 的租约列，后者看记录表的状态）。
package app

import "log"

// 发货租约时长
//
// 60 秒的取法：一次发货是「一条 UPDATE + 一条 INSERT + 若干次查表」，
// 正常情况下远小于 1 秒；60 秒足够覆盖 DB 抖动，又短到「执行者真的死了
// 之后一分钟内就有人接手」。更长会让卡住的单白白多躺几分钟，更短则容易
// 在 DB 慢查询时被另一个执行者抢走 → 重复发货。
const deliverLeaseSeconds = 60

// deliverClaimResult 认领结果
type deliverClaimResult int

const (
	// claimOK 认领成功，可以发货
	claimOK deliverClaimResult = iota
	// claimBusy 别人正持有租约（可能还活着），本轮不碰
	claimBusy
	// claimNotEligible 订单状态已不允许发货（非 PAID / 已标记发货结果）
	claimNotEligible
)

// claimDeliver 用一条带条件的 UPDATE 认领发货权
//
// ## 为什么是「一条 UPDATE」而不是「先 SELECT 再 UPDATE」
//
// 先读后写之间必然有窗口：两个恢复者同时读到「租约为空」，然后都去写，
// 后写的那个覆盖先写的，两人都以为自己拿到了租约 → 同一单发两次。
// 把判据全塞进 WHERE，MySQL 的行锁会把并发的两条 UPDATE 串行化，
// 只有第一条能返回 affected=1。
//
// ## WHERE 里每一项的必要性
//
//	status = PAID            只给已确认收款的单发货
//	deliver_state = ''       已标记发货结果（含 FAILED/PARTIAL）一律不再碰：
//	                         FAILED 要人工补、PARTIAL 只补等级，自动重跑都是错的
//	(lease_until IS NULL OR lease_until < NOW())  租约过期才可抢
//
// deliver_state 用 IS NULL 兼容老行（列是 NOT NULL DEFAULT ''，但历史数据
// 可能有 NULL 残留，用 = '' 会把它们永久排除在恢复之外）。
func (a *App) claimDeliver(outTradeNo, owner string) (deliverClaimResult, error) {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return claimNotEligible, nil
	}
	affected, _, err := a.DB.Exec(
		"UPDATE pay_orders SET deliver_lease_owner=?, "+
			"deliver_lease_until=DATE_ADD(NOW(), INTERVAL ? SECOND) "+
			"WHERE out_trade_no=? AND status=? AND (deliver_state='' OR deliver_state IS NULL) "+
			"AND (deliver_lease_until IS NULL OR deliver_lease_until < NOW())",
		owner, deliverLeaseSeconds, outTradeNo, PayStatusPaid)
	if err != nil {
		return claimNotEligible, err
	}
	if affected == 1 {
		return claimOK, nil
	}
	// 影响 0 行有两种可能，必须分开：租约被别人占着（下轮再来）
	// 与「订单已经不是可发货状态」（永远别再来）。区分方法是回读一次
	// 订单，看是哪一项条件不满足。
	row, rerr := a.DB.QueryRow(
		"SELECT status, deliver_state, "+
			"(deliver_lease_until IS NOT NULL AND deliver_lease_until >= NOW()) AS leased "+
			"FROM pay_orders WHERE out_trade_no=? LIMIT 1", outTradeNo)
	if rerr != nil || row == nil {
		return claimNotEligible, rerr
	}
	if strOf(row, "status") != PayStatusPaid {
		return claimNotEligible, nil
	}
	if st := strOf(row, "deliver_state"); st != "" {
		return claimNotEligible, nil
	}
	if intOf(row, "leased") == 1 {
		return claimBusy, nil
	}
	// 条件都满足却 0 行：并发下另一个执行者刚写完又释放了。
	// 当成 busy 处理，下一轮会重新竞争。
	return claimBusy, nil
}

// releaseDeliverLease 释放租约（发货结束后调用，让后续恢复立刻可竞争）
//
// 为什么必须释放：不释放的话，一笔发货成功的单在租约到期前一直「被占着」。
// 虽然它已标记 DELIVERED、本来也不会再被扫到，但异常路径（发货失败标
// FAILED）下留着租约会让「人工补发后的自动核对」多等一分钟。
func (a *App) releaseDeliverLease(outTradeNo string) {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return
	}
	if _, _, err := a.DB.Exec(
		"UPDATE pay_orders SET deliver_lease_until=NULL WHERE out_trade_no=?", outTradeNo); err != nil {
		log.Printf("pay: 释放发货租约失败 out_trade_no=%s: %v", outTradeNo, err)
	}
}
