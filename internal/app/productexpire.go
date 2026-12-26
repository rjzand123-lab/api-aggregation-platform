// 超时未支付订单的关闭与库存归还。
//
// ## 为什么必须有这一步
//
// 库存是「下单即扣」的（见 productstock.go 的理由）。若没有归还，
// 用户点一次下单又不付钱，那件商品就永久少一份——被放弃的订单会把
// 库存一点点吃掉，最后货架上显示售罄，实际一件都没卖出去。
//
// ## 幂等靠什么
//
// 靠 pay_orders 的状态条件：
//
//	UPDATE pay_orders SET status=CLOSED WHERE id=? AND status=CREATED
//
// 只有影响 1 行才归还库存。第二轮扫描时那笔单已是 CLOSED，影响 0 行，
// 于是库存不会被重复加。**不能用「先 SELECT 看状态，再 UPDATE」**：
// 并发两个进程（或同一进程的两轮 tick 重叠）会同时读到 CREATED。
//
// ## 为什么不是每轮都全表扫
//
// expire_at 上有索引，条件（status + expire_at）本身就把范围收得很窄。
// 每轮最多处理一批（payExpireBatch），防止一次积压几万单时把这一轮
// 卡住几十秒——调度器是单 goroutine 的，卡住会影响其它定时任务。
package app

import (
	"errors"
	"log"
	"strings"
)

// payExpireBatch 单轮最多关闭多少笔超时订单
//
// 200 是一个折中：正常运营时一轮远到不了这个数（订单本来就不多），
// 而异常积压时它保证一轮不会跑太久（每笔两条 UPDATE，200 笔约 400 次往返）。
const payExpireBatch = 200

// PayExpireOrders 关闭超时未支付订单并归还库存，返回本轮关闭笔数
//
// 没有 product_id 的单（自定义金额充值）同样要关：不关的话它会一直占着
// 「CREATED 且已过期」的扫描结果，每轮都被取出来重试一次，永远关不掉。
// 只是它没有库存可还，跳过归还那一步。
func (a *App) PayExpireOrders() int {
	if a == nil || a.DB == nil {
		return 0
	}
	// 扫描条件分两支（2026-12-05）
	//
	//	① expire_at 有值且已过期  —— 正常路径，平台给了或本地兜底写的
	//	② expire_at 为 NULL 且建单已超过 payExpireOrphanAfter —— 孤儿单
	//
	// 第二支是本次修复的核心：旧条件要求 expire_at IS NOT NULL，
	// 平台不返回该字段的单永远不会被扫到，库存被永久占用而无人察觉
	// （订单 293 卡了 21 小时即此）。按 created_at 兜底才能让这类单
	// 最终释放库存。
	//
	// 为什么要留 payExpireOrphanAfter 这个缓冲：建单与平台回填之间有时间差，
	// 若把「expire_at 为空」立刻当过期，会在平台还没回填时就把刚生成的
	// 二维码作废，用户拿着还能付的码却付不进去。
	rows, err := a.DB.Query(
		`SELECT id, out_trade_no, product_id FROM pay_orders
		 WHERE status = ?
		   AND (
		     (expire_at IS NOT NULL AND expire_at < NOW())
		     OR (expire_at IS NULL AND created_at < ?)
		   )
		 ORDER BY id ASC LIMIT ?`,
		PayStatusCreated,
		a.Now().Add(-payExpireOrphanAfter).Format("2006-01-02 15:04:05"),
		payExpireBatch)
	if err != nil {
		return 0
	}
	closed := 0
	for _, row := range rows {
		if a.closeExpiredOrder(intOf(row, "id"), strOf(row, "out_trade_no"), strOf(row, "product_id")) {
			closed++
		}
	}
	if closed > 0 {
		log.Printf("pay: 超时未支付订单已关闭 %d 笔，库存已归还", closed)
	}
	return closed
}

// ClosePayOrderForRepay 用户点「续付」时关闭原订单并归还库存
//
// ## 为什么必须关掉旧单
//
// 续付是「重新建一笔」而不是「把旧链接再拿出来」——旧单在平台侧可能已
// 过期或关闭，而且它的 expire_at 已过（或即将过），扫单任务会在下一轮
// 把它关掉并归还库存。若不在这里先关，会出现「用户付了钱、货已还回去」。
//
// ## 为什么复用 closeExpiredOrder 的判据
//
// 与超时关单是同一件事：把 CREATED 改成 CLOSED 且归还库存，幂等靠
// UPDATE 的 status 条件。另写一套会让两条路径的竞态行为不一致——
// 而竞态恰恰是这块最容易出错的地方（用户点续付的同一刻可能刚付款成功）。
//
// 返回 nil 表示「旧单已不再是 CREATED」（被关掉、或刚好付款成功），
// 这两种情况都不该阻止调用方继续建新单：
//
//	已关闭 → 正常，继续建新单
//	已付款 → 用户其实付成功了，建新单会让它多付一次，所以由调用方
//	         重新查一次状态再决定（见 userPayRepay 的二次校验）
func (a *App) ClosePayOrderForRepay(outTradeNo string) error {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return errors.New("订单号不能为空")
	}
	row, err := a.DB.QueryRow(
		"SELECT id, product_id FROM pay_orders WHERE out_trade_no = ? LIMIT 1", outTradeNo)
	if err != nil || row == nil {
		return errors.New("订单不存在")
	}
	a.closeExpiredOrder(intOf(row, "id"), outTradeNo, strOf(row, "product_id"))
	return nil
}

// closeExpiredOrder 关闭一笔订单并归还库存（返回是否真的关闭了）
//
// 状态条件写在 WHERE 里，是本文件唯一的幂等判据：
//
//	影响 1 行 → 这一轮由我关的，继续归还库存
//	影响 0 行 → 已被别人（上一轮 / 并发实例 / 用户自己付了）改过，什么都不做
//
// 注意「用户刚好在这一刻付了钱」的竞态：若入账先把它改成 PAID，
// 这里的 UPDATE 影响 0 行 → 不归还库存，钱与货一致；
// 若这里先关成 CLOSED，入账那边会走 payDecisionManual（平台说已付但
// 本地已放弃）留给人核对，不会静默吞掉。两个方向的结局都是安全的。
func (a *App) closeExpiredOrder(orderID int, outTradeNo, productID string) bool {
	if orderID <= 0 {
		return false
	}
	affected, _, err := a.DB.Exec(
		"UPDATE pay_orders SET status = ? WHERE id = ? AND status = ?",
		PayStatusClosed, orderID, PayStatusCreated)
	if err != nil || affected != 1 {
		return false
	}
	// 走到这里说明这笔单是本轮关掉的，库存必须还。
	// 商品可能已被删除（ProductReturnStock 影响 0 行），那是正常情况：
	// 库存随商品一起消失了，没有「还回去」的对象。
	if pid := AtoiSafe(productID); pid > 0 {
		// 走按订单幂等的归还：建单失败与超时关单可能并发碰同一笔单，
		// 直接调 ProductReturnStock 会让一份货被还两次（库存虚增）。
		if !a.ProductReleaseOrderStock(orderID, pid) {
			log.Printf("pay: 订单 %s 的库存未归还（已归还过或商品已删除）product_id=%d",
				outTradeNo, pid)
		}
	}
	return true
}

// maybePayExpire 关闭超时未支付订单并归还库存（调度器每分钟一轮）
//
// 为什么挂在调度器而不是新建一个定时器：项目已有唯一的 ticker
// （scheduler.go 的 tick），多一个 goroutine 就多一处「忘了 Stop」的
// 泄漏面，而这件事本来就是分钟级粒度，塞进现有一轮最省心。
//
// 为什么放在 productexpire.go 而不是 scheduler.go：scheduler.go 已接近
// 200 行目标线，而本函数与上面的 PayExpireOrders 是同一件事的两半
// （谁触发 / 怎么执行），分开放反而要来回跳文件才能读完。
func (s *workerTasks) maybePayExpire() {
	if s == nil || s.app == nil {
		return
	}
	// 先查单再关单：顺序不能反。反过来的话，一笔「刚付完但回调丢了」的单
	// 会先被关成 CLOSED，随后查单落到 payDecisionManual（钱收了只留日志，
	// 要人工补），而先查单就能直接入账。查询条件也互斥：本函数关的是
	// 已过期单，查单扫的是未过期单，两边不会处理同一笔。
	s.app.PaySweepPending()
	s.app.PayExpireOrders()
}
