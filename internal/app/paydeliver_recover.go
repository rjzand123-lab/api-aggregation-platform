// 发货崩溃恢复：把「钱收了、货没发」的订单捞回来。
//
// ## 它修的是什么事故
//
// settlePaidOrder 先 `UPDATE pay_orders SET status='PAID' WHERE status='CREATED'`，
// 再调发货。两条语句之间没有原子性，进程在这中间死掉（重启 / OOM / kill），
// 订单就永久停在「PAID + deliver_state 空」。重复回调也救不回来——
// paySettleDecision 看到订单已 PAID 直接判 skip，连发货都不试。
// 于是这笔单只有人工看日志才能发现。
//
// ## 判据为什么收得这么紧
//
// 候选集 = 以下**全部**满足：
//
//	status = PAID                     只捞已确认收款的单
//	deliver_state 为空               已标 DELIVERED/FAILED/PARTIAL 的一律不碰
//	product_id 非空且商品真实存在      排除自定义金额充值（本来就无货可发）
//	paid_at 早于宽限期                排除「正在发货」的并发窗口
//	租约为空或已过期                  排除「有人正在发」
//	发货记录不存在或是 PREPARED        排除「副作用已发生过」
//
// 每一条都是「少了它就会重复发货」的硬约束，不是保守起见加的余量：
//
//	放宽 deliver_state → 自动重试 FAILED，而 FAILED 可能已经发了一半
//	放宽商品存在     → 每轮扫到所有充值单，日志刷爆且白查库
//	放宽宽限期       → 与仍在运行的执行者并发，重复加钱
//	放宽记录         → 崩溃在发货途中时整单重跑，重复加钱
//
// ## 为什么挂在现有 ticker 上而不新增定时器
//
// 与 maybePayExpire 同样的理由：Scheduler 已是每分钟一轮的单 goroutine，
// 再起一个 ticker 就要自己做重入保护。挂在 tick 上天然串行，
// 且多台机器之间靠订单行租约互斥，不需要额外协调。
package app

import (
	"log"
	"time"
)

const (
	// deliverRecoverGrace 宽限期：付款后多久才开始考虑「这是不是卡住了」
	//
	// 5 分钟的依据：正常发货是同步做完的（毫秒级），能被看到的延迟只有
	// DB 抖动与 GC 停顿。留 5 分钟意味着「只要进程还活着就一定能自己发完」，
	// 从而把自动恢复严格限制在「进程真的死过」这一种场景。
	//
	// 放宽的代价是卡住的单多躺几分钟（有告警日志，可接受）；
	// 收紧的代价是可能与活着的执行者并发发货（重复加钱，不可接受）。
	deliverRecoverGrace = 5 * time.Minute
	// deliverRecoverBatch 单轮最多处理几笔
	//
	// 与 paySweepBatch 同口径：调度器是单 goroutine，必须限住单轮时长，
	// 否则一笔卡住的单拖慢整轮，连带其他维护任务（日志清理等）都延后。
	deliverRecoverBatch = 10
)

// deliverRecoverCandidate 一笔待恢复的订单
type deliverRecoverCandidate struct {
	OutTradeNo string
	ProductID  string
}

// PayDeliverRecover 扫一轮并恢复卡住的订单，返回本轮恢复成功的笔数
//
// 对外可调用（调度器与单订单恢复共用）：调用方不需要知道判据细节，
// 只需要「尽力而为，失败不影响别的任务」。
func (a *App) PayDeliverRecover() int {
	if a == nil || a.DB == nil {
		return 0
	}
	cands, err := a.deliverRecoverCandidates()
	if err != nil {
		log.Printf("pay: 扫描待恢复发货订单失败: %v", err)
		return 0
	}
	done := 0
	for _, c := range cands {
		if a.recoverOneDeliver(c.OutTradeNo) {
			done++
		}
	}
	if done > 0 {
		log.Printf("pay: 发货崩溃恢复完成 %d 笔（本轮候选 %d 笔）", done, len(cands))
	}
	// 修不了的必须喊出来（见 paydeliver_audit.go）：
	// 只做恢复的话，「不符合自动恢复条件」的单会永远静悄悄地躺着——
	// 生产库里的 889 号单就是这种情况（PAID、paid_at 空、商品已删）。
	a.PayDeliverAuditStuck()
	return done
}

// deliverRecoverCandidates 找出「疑似卡住」的订单
//
// ## 为什么 product_id 用 JOIN 而不是只判非空
//
// 判非空只能排除「没挂商品」的充值单；商品被删的订单（product_id 有值、
// 商品行没了）依然会被捞进来，而那种单的 deliverPaidOrder 走的是
// 「按充值兜底」分支——重跑它等于再加一次余额。JOIN 上 products 并
// 要求商品真实存在，才能把这类单排除在自动恢复之外（它们由人工处理）。
//
// 用 INNER JOIN 而不是 EXISTS：需要顺带确认商品种类可发，且 MySQL 对
// 这种「小结果集 JOIN 大表」的代价估算比相关子查询更准。
func (a *App) deliverRecoverCandidates() ([]deliverRecoverCandidate, error) {
	before := a.Now().Add(-deliverRecoverGrace).Format("2006-01-02 15:04:05")
	// ## 2026-12-08：快照单也要能自动恢复（自定义额度包）
	//
	// 原判据是「JOIN products 且商品存在」，隐含假设「有货的单都挂商品」。
	// 自定义额度包打破了这个假设：它没有商品行，货全在订单快照里。
	// 只按 JOIN 筛，这类单一旦在「已入账、未发货」之间崩溃就**永远捞不回来**
	// （回调重放会因订单已 PAID 被跳过，人工也无从知道该补什么）。
	//
	// 现在两种都算候选：
	//
	//	① 挂了商品且商品还在  → 按商品发货（历史路径）
	//	② 有快照（product_kind 非空）→ 按快照发货（自定义包）
	//
	// 两者都排除「没挂商品也没快照」的纯充值单——它们本来就无货可发，
	// 每轮扫进来只会把日志刷爆。
	rows, err := a.DB.Query(
		"SELECT o.out_trade_no AS out_trade_no, COALESCE(o.product_id, '') AS product_id "+
			"FROM pay_orders o LEFT JOIN products p ON p.id = o.product_id "+
			"WHERE o.status=? AND (o.deliver_state='' OR o.deliver_state IS NULL) "+
			"AND (p.id IS NOT NULL OR o.product_kind IS NOT NULL) "+
			"AND o.paid_at IS NOT NULL AND o.paid_at < ? "+
			"AND (o.deliver_lease_until IS NULL OR o.deliver_lease_until < NOW()) "+
			"ORDER BY o.id ASC LIMIT ?",
		PayStatusPaid, before, deliverRecoverBatch)
	if err != nil {
		return nil, err
	}
	out := make([]deliverRecoverCandidate, 0, len(rows))
	for _, row := range rows {
		no := strOf(row, "out_trade_no")
		if no == "" {
			continue
		}
		out = append(out, deliverRecoverCandidate{
			OutTradeNo: no, ProductID: strOf(row, "product_id"),
		})
	}
	return out, nil
}

// recoverOneDeliver 恢复单笔订单，返回是否真的执行了发货
//
// 走的是与回调**完全同一条**发货入口（deliverPaidOrderGuarded）：
// 判据、闸门、租约都在那里，这里不做第二套判断。这样「回调触发」
// 与「定时扫描触发」不可能出现两套不一致的规则。
func (a *App) recoverOneDeliver(outTradeNo string) bool {
	order, err := a.PayOrderByNo(outTradeNo)
	if err != nil || order == nil {
		return false
	}
	// 读出来之后要再复核一次状态：从 SELECT 到认领之间可能有人把它发完了。
	// 这一层不能省——deliver_state 是订单侧的事实，认领 UPDATE 也会检查它，
	// 但提前挡掉能少一次无意义的写。
	if order.Status != PayStatusPaid {
		return false
	}
	if st := a.orderDeliverState(outTradeNo); st != "" {
		return false
	}
	if a.deliverRecordState(outTradeNo) == deliverRecordApplying {
		// 上一轮发货崩在副作用中间：绝不能自动重跑，只能交人工。
		a.deliverRecordSet(outTradeNo, deliverRecordUncertain,
			"恢复时发现上次发货中断，副作用可能已落库，需人工核对")
		log.Printf("pay: 【发货中断·需人工核对】out_trade_no=%s user_id=%d product_id=%s "+
			"amount_fen=%d 上次发货在副作用开始后中断，禁止自动重发",
			outTradeNo, order.UserID, order.ProductID, order.Amount)
		return false
	}
	if !a.deliverPaidOrderGuarded(order) {
		return false
	}
	log.Printf("pay: 【发货崩溃恢复】已补发 out_trade_no=%s user_id=%d product_id=%s amount_fen=%d",
		outTradeNo, order.UserID, order.ProductID, order.Amount)
	return true
}

// maybeDeliverRecover 调度器入口：每轮补发一次卡住的订单
//
// 为什么把方法写在本文件而不是 scheduler.go：scheduler.go 已是 200 行，
// 且它与 productexpire.go 的 maybePayExpire 同属「支付相关的维护任务」，
// 与自己的实现放在一起，改判据时不用跨两个文件对照。
//
// 无锁、无标记：恢复本身靠订单行租约互斥，多进程同时跑也只有一个能发出货。
func (s *workerTasks) maybeDeliverRecover() {
	s.app.PayDeliverRecover()
}
