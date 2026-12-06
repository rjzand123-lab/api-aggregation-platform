// 带闸门的发货入口：把「谁在发、发到哪一步」变成落库事实。
//
// 为什么要在 deliverPaidOrder 外面再包一层，而不是直接改它：
//
//	deliverPaidOrder 是「该发什么货」的纯业务分支，被调用时已经假定
//	「我拿到了这一单的发货权」。把认领/记录/租约塞进去会让它同时承担
//	「发什么」与「凭什么由我发」两件事，而后者一旦出错（比如记录写失败
//	被吞掉），表现是重复发货——却要去业务分支里找原因。
//
// 所以分工是：paydeliver_claim.go 负责**资格**（租约），本文件负责
// **顺序**（唯一记录 + 发货 + 落状态），deliverPaidOrder 负责**内容**。
// 本文件永远返回「有没有发出去」，不返回 error：回调方不能被要求重试
// （钱已到账，重试也会被跳过）。
package app

import "log"

// deliverPaidOrderGuarded 带闸门的发货：认领 → 登记 → 发货 → 落状态
//
// 返回 true 表示本次真的执行了发货（不代表成功，成功与否看 deliver_state）。
// 返回 false 表示没发：资格不符、别人在发、或记录显示副作用已发生过。
//
// ## 三种调用方的期望各不相同
//
//	正常回调（订单刚被条件 UPDATE 改成 PAID）：必然拿到租约，正常发货
//	重复回调（订单早已 PAID）：拿不到资格，直接返回，不再发货
//	崩溃恢复（PAID + deliver_state 空 + 超宽限期）：与上面两条竞争同一把锁
//
// 正因为三种调用方共用这一个入口，重复回调才天然只会触发一次恢复，
// 不需要在回调里另写一套判据。
func (a *App) deliverPaidOrderGuarded(order *PayOrder) bool {
	if a == nil || a.DB == nil || order == nil || order.OutTradeNo == "" {
		return false
	}
	owner := deliverOwnerTag()
	res, err := a.claimDeliver(order.OutTradeNo, owner)
	if err != nil {
		log.Printf("pay: 认领发货权失败 out_trade_no=%s: %v", order.OutTradeNo, err)
		return false
	}
	if res != claimOK {
		return false
	}
	defer a.releaseDeliverLease(order.OutTradeNo)

	// 认领成功后再过唯一记录闸：租约防「同时」，记录防「重来」。
	// 两者缺一不可（见 paydeliver_record.go 文件头）。
	if !a.deliverRecordAcquire(order, owner) {
		// 已有记录 = 这一单的副作用开始过。
		//
		// 绝不能因为「记录不是 DELIVERED」就重发：PREPARED 说明还没开始
		// （但那时租约也该是空的，能走到这里说明是异常并发），APPLYING
		// 说明可能已经发了。两种情况都交人工核对，而不是赌一把。
		state := a.deliverRecordState(order.OutTradeNo)
		if state == deliverRecordPrepared {
			// 唯一可能安全续做的情况：登记了但副作用一定没开始。
			// 用条件 UPDATE 把 PREPARED 推进到 APPLYING，只有一个执行者能成功。
			//
			// 推进成功后直接走 deliverRecordExecute，**不能**再调
			// deliverRecordRun——那个函数会再推进一次，而此刻状态已是
			// APPLYING，第二次推进必然失败并直接返回，于是货没发出去、
			// 调用方却以为发了（这个坑真的踩过：用例断言流水 0 条才暴露）。
			if a.deliverRecordPromote(order.OutTradeNo, owner) {
				a.deliverRecordExecute(order)
				return true
			}
		}
		log.Printf("pay: 发货记录已存在，跳过自动发货 out_trade_no=%s state=%s（需人工核对）",
			order.OutTradeNo, state)
		if state == deliverRecordApplying {
			a.deliverRecordSet(order.OutTradeNo, deliverRecordUncertain,
				"发货中断且副作用可能已落库，需人工核对后再决定是否补发")
		}
		return false
	}
	return a.deliverRecordRun(order, owner)
}

// deliverRecordPromote 把记录从 PREPARED 推进到 APPLYING（条件 UPDATE）
//
// 只有 PREPARED → APPLYING 允许被抢占：这是「登记了但一定没开始」的唯一状态。
// 返回 false 说明别的执行者已经推进过，本执行者必须退出。
func (a *App) deliverRecordPromote(outTradeNo, owner string) bool {
	if a == nil || a.DB == nil {
		return false
	}
	affected, _, err := a.DB.Exec(
		"UPDATE pay_deliver_records SET state=?, owner=? WHERE out_trade_no=? AND state=?",
		deliverRecordApplying, owner, outTradeNo, deliverRecordPrepared)
	if err != nil {
		log.Printf("pay: 推进发货记录失败 out_trade_no=%s: %v", outTradeNo, err)
		return false
	}
	return affected == 1
}

// deliverRecordRun 先把记录推到 APPLYING，再发货，最后回写结果
//
// 顺序不能换：APPLYING 必须在**调用发货之前**落库，否则「发货途中崩溃」
// 这件事在库里留不下任何痕迹，恢复任务会把整单重跑一遍。
func (a *App) deliverRecordRun(order *PayOrder, owner string) bool {
	if !a.deliverRecordPromote(order.OutTradeNo, owner) {
		return false
	}
	a.deliverRecordExecute(order)
	return true
}

// deliverRecordExecute 执行发货并回写记录（调用前记录必须已是 APPLYING）
//
// 单独拆出来是为了让「已推进」的调用方不必再推进一次。推进是**一次性**的
// 状态迁移（PREPARED → APPLYING），重复推进必然失败，把它和执行绑在一起
// 就会造出「推进过了却发不出货」的路径。
func (a *App) deliverRecordExecute(order *PayOrder) {
	a.deliverPaidOrder(order)
	a.deliverRecordSyncFromOrder(order)
}

// deliverRecordSyncFromOrder 把订单的 deliver_state 抄进发货记录
//
// 为什么不直接在 deliverPaidOrder 里写记录：那个函数的返回值表达不了
// 「发了一半」，而记录要能区分 FAILED 与 PARTIAL。以订单落库的
// deliver_state 为准抄一次，是唯一不会产生第二套真相的做法。
func (a *App) deliverRecordSyncFromOrder(order *PayOrder) {
	if order == nil {
		return
	}
	state := a.orderDeliverState(order.OutTradeNo)
	switch state {
	case DeliverStateDone, DeliverStateFailed, DeliverStatePartial:
		a.deliverRecordSet(order.OutTradeNo, state, "发货结束，状态已同步订单")
	default:
		// 订单没被标记：说明发货函数走了「无需发货」分支
		// （自定义金额充值 / 商品已删已按充值兜底）。
		a.deliverRecordSet(order.OutTradeNo, deliverRecordSkipped,
			"无需发货（无商品或已按充值兜底）")
	}
}
