// 支付发货的**唯一记录**与**订单级租约**：崩溃恢复的两个基础设施。
//
// 从 productdeliver.go 拆出。那个文件回答「该发什么货」，本文件回答
// 「谁来发、发到哪一步了」——后者才是崩溃恢复唯一依赖的事实。
//
// ## 两样东西各自解决什么
//
//  1. **唯一记录**（pay_deliver_records，uk_out_trade_no）：
//     发货前先 INSERT 一行，靠唯一键让「同一订单只有一个执行者能开始」。
//     它的 state 是恢复时的唯一判据：PREPARED=副作用一定没开始（可续做），
//     APPLYING=可能已落库（绝不能自动重跑），其余=已终结（永不重跑）。
//  2. **租约**（pay_orders.deliver_lease_until）：
//     记录只能防「两个执行者同时开始」，防不住「先开始的那个还活着、
//     只是慢」。租约带过期时间，未过期的租约一律视为「有人正在发」，
//     恢复者只能等——这比「按记录猜对方死了没有」可靠。
//
// ## 为什么记录 INSERT 失败要放行
//
// 记录是**额外**保险，不能变成新的单点故障：表缺失 / DB 抖动时若直接
// 不发货，就从「极少数崩溃场景丢货」恶化成「所有单都丢货」。放行后退回
// 原行为（靠 settlePaidOrder 的 status='CREATED' 条件 UPDATE 幂等），
// 安全性与改造前一致，只是少了一层保护。
package app

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
)

// 发货记录状态（pay_deliver_records.state 的取值）
//
// DELIVERED / FAILED / PARTIAL 直接复用 DeliverStateDone 等常量：它们与
// pay_orders.deliver_state 同义，分成两套写法只会在对账时对不上。
const (
	// deliverRecordPrepared 已登记、副作用未开始
	//
	// 这是**唯一**允许自动续做的状态：登记与发货之间没有副作用，
	// 重跑一次不会多给用户任何东西。
	deliverRecordPrepared = "PREPARED"
	// deliverRecordApplying 发货已开始，副作用可能已落库
	//
	// 必须在调用发货函数**之前**写入。写晚了（比如发货后才写）这个
	// 状态就永远观察不到，崩溃恢复会把「发了一半」的单整单重跑。
	deliverRecordApplying = "APPLYING"
	// deliverRecordUncertain 发货中断且无法判断副作用落了多少
	//
	// 只能交人工核对。绝不能因为「不确定」就再发一次——那是在赌
	// 用户没拿到，赌输就是白送一份。
	deliverRecordUncertain = "UNCERTAIN"
	// deliverRecordSkipped 无需发货（发货函数走到了「没有商品」分支）
	deliverRecordSkipped = "SKIPPED"
)

// deliverOwnerSeq 同进程内的执行者序号（区分同主机同进程的多次认领）
var deliverOwnerSeq uint64

// deliverOwnerTag 生成执行者标识（主机名#pid#序号）
//
// 为什么要带序号：同一进程可能先发一次失败、再被恢复任务重发一次，
// 只有 pid 的话两次记录长得一模一样，事后无法分辨是哪一次把货发出去的。
func deliverOwnerTag() string {
	host, _ := os.Hostname()
	if len(host) > 24 {
		host = host[:24]
	}
	return fmt.Sprintf("%s#%d#%d", host, os.Getpid(), atomic.AddUint64(&deliverOwnerSeq, 1))
}

// isDuplicateRowErr 判断是否唯一键冲突（MySQL 1062）
//
// 不引 database/sql 的错误码：本项目用的是自研 mydb，拿不到 typed error，
// 只能按报文匹配（与 migrate_probe.go 的 isDuplicateSchemaErr 同口径）。
func isDuplicateRowErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "error 1062") || strings.Contains(msg, "Duplicate entry")
}

// deliverRecordAcquire 尝试占住这笔单的发货权
//
// 返回 true = 可以发货（首次登记成功，或记录表不可用而放行）。
// 返回 false = 已有记录，说明副作用已经（或正在）发生，绝不能重发。
func (a *App) deliverRecordAcquire(order *PayOrder, owner string) bool {
	if a == nil || a.DB == nil || order == nil || order.OutTradeNo == "" {
		return false
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO pay_deliver_records "+
			"(out_trade_no, user_id, product_id, amount_fen, state, owner, note) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?)",
		order.OutTradeNo, order.UserID, order.ProductID, order.Amount,
		deliverRecordPrepared, owner, "")
	if err == nil {
		return true
	}
	if isDuplicateRowErr(err) {
		return false
	}
	// 表缺失/DB 抖动：放行（见文件头「为什么记录 INSERT 失败要放行」）
	log.Printf("pay: 发货记录写入失败(放行，退回条件UPDATE幂等) out_trade_no=%s: %v",
		order.OutTradeNo, err)
	return true
}

// deliverRecordSet 更新记录状态（写失败只记日志：它是旁路信息）
func (a *App) deliverRecordSet(outTradeNo, state, note string) {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return
	}
	if _, _, err := a.DB.Exec(
		"UPDATE pay_deliver_records SET state=?, note=? WHERE out_trade_no=?",
		state, truncateUTF8(note, 200), outTradeNo); err != nil {
		log.Printf("pay: 写发货记录状态失败 out_trade_no=%s state=%s: %v",
			outTradeNo, state, err)
	}
}

// deliverRecordState 读记录状态（无记录返回空串）
func (a *App) deliverRecordState(outTradeNo string) string {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return ""
	}
	row, err := a.DB.QueryRow(
		"SELECT state FROM pay_deliver_records WHERE out_trade_no=? LIMIT 1", outTradeNo)
	if err != nil || row == nil {
		return ""
	}
	return strOf(row, "state")
}

// orderDeliverState 读订单当前的 deliver_state（空串 = 未标记）
func (a *App) orderDeliverState(outTradeNo string) string {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return ""
	}
	row, err := a.DB.QueryRow(
		"SELECT deliver_state FROM pay_orders WHERE out_trade_no=? LIMIT 1", outTradeNo)
	if err != nil || row == nil {
		return ""
	}
	return strOf(row, "deliver_state")
}
