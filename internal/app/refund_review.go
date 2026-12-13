// 退款审核：通过 / 拒绝（2026-12-07）。
//
// ## 为什么这里是「唯一会改动订单状态」的地方
//
// 在此之前全仓没有任何代码把订单写成 REFUNDED（见 docs/code-review-20261207
// 第 8 条），而后台统计与用户端文案都在读它。本文件把这条边补齐，
// 并且只允许 **PAID → REFUNDED** 一条边：带条件的 UPDATE 影响 0 行即拒绝，
// 绝不出现「CREATED 直接变 REFUNDED」或「REFUNDED → PAID」的跳变。
//
// ## 为什么通过时必须连作废批次一起做
//
// 只改订单状态就是「钱退了、额度还留着」。三件事必须在同一事务里：
//
//	① pay_refunds  PENDING → APPROVED（带 status=PENDING 条件）
//	② pay_orders   PAID    → REFUNDED（带 status=PAID 条件）
//	③ 批次剩余清零 + enabled=0 + remark 标记
//
// 任何一步影响行数不对就整体回滚 —— 宁可让管理员重试一次，
// 也不能留下「退了钱但额度还在」的中间态。
//
// ## 为什么不自动调支付渠道退款
//
// 平台 /pay/refund 从未被调用过（没有任何线上验证），而且退款到哪个账户、
// 走哪条通道属于线下决定。所以审核通过只是「我方账务上承认这笔钱要退」，
// 实际打款由人拿着订单号去渠道后台操作，凭证与时间写在审核备注里。
//
// 余额支付单（2026-12-08）是上面唯一说法的例外：钱当初从余额扣的，没有平台
// 单可退，所以事务里必须把钱加回余额（见 refund_balance.go）。
//
// 豁免：220 行（200 目标线之上、240 死线之下）。原因：审批的「前置校验」
// 与「事务三步」必须连着读——金额上限、可退口径、作废与退款方向在同一个
// 判断里互相约束，拆开后任何一半都看不出「为什么这里不能退款」。
package app

import (
	"errors"
	"log"
	"strings"

	"aiapigo/internal/mydb"
)

// 审核用 SQL（全部带来源状态条件：幂等与状态机都靠影响行数判定）
const (
	refundApproveSQL = "UPDATE pay_refunds SET status = ?, approved_fen = ?, auditor = ?, " +
		"audit_remark = ?, reviewed_at = NOW() WHERE id = ? AND status = ?"
	refundRejectSQL = "UPDATE pay_refunds SET status = ?, auditor = ?, " +
		"audit_remark = ?, reviewed_at = NOW() WHERE id = ? AND status = ?"
	refundOrderToRefundedSQL = "UPDATE pay_orders SET status = ? WHERE out_trade_no = ? AND status = ?"
)

// 审核过程中的冲突错误（都折叠成可读文案，不把 SQL 细节丢给前端）
var (
	errRefundReviewed    = errors.New("退款申请已被处理")
	errRefundOrderUnpaid = errors.New("订单状态不允许退款")
	errRefundNeedAmount  = errors.New("未关联额度批次，必须人工填写退款金额")
	errRefundNeedReason  = errors.New("拒绝时必须填写原因")
)

// PayRefundReview 审核一笔退款申请
//
// approve=true 通过（需给出金额，0 表示用服务端算出的可退金额）；
// approve=false 拒绝（必须给出原因，且**不改订单状态**，用户可再次申请）。
func (a *App) PayRefundReview(id int64, approve bool, amountFen int, auditor, remark string) (*PayRefund, error) {
	r := a.refundByID(id)
	if r == nil {
		return nil, ErrRefundNotFound
	}
	if r.Status != RefundStatusPending {
		return nil, payUserErr("该申请已处理（当前：" + refundStatusText(r.Status) + "），不能重复审核")
	}
	remark = TruncRunes(strings.TrimSpace(remark), 500)
	if strings.TrimSpace(auditor) == "" {
		auditor = "admin"
	}
	if !approve {
		if remark == "" {
			return nil, errRefundNeedReason
		}
		if err := a.rejectRefund(r, auditor, remark); err != nil {
			return nil, err
		}
		return a.refundByID(id), nil
	}
	if err := a.approveRefund(r, amountFen, auditor, remark); err != nil {
		return nil, err
	}
	return a.refundByID(id), nil
}

// rejectRefund 拒绝：只改退款单，订单与额度都不动
//
// 刻意**不锁死订单**：被拒后用户仍可再次申请（新的幂等键），
// 政策调整（比如从「一律不退」改为「按未消耗退」）时不需要改数据。
func (a *App) rejectRefund(r *PayRefund, auditor, remark string) error {
	aff, _, err := a.DB.Exec(refundRejectSQL,
		RefundStatusRejected, auditor, remark, r.ID, RefundStatusPending)
	if err != nil {
		log.Printf("refund: 拒绝退款单失败 id=%d: %v", r.ID, err)
		return errors.New("审核失败，请稍后重试")
	}
	if aff != 1 {
		return errRefundReviewed
	}
	log.Printf("refund: 已拒绝退款 id=%d out_trade_no=%s auditor=%s", r.ID, r.OutTradeNo, auditor)
	return nil
}

// approveRefund 通过：退款单 + 订单状态 + 作废批次，三件事一个事务
func (a *App) approveRefund(r *PayRefund, amountFen int, auditor, remark string) error {
	// 未关联批次时不许「默认退全额」：那个数只是上限，不是算出来的结论。
	// 钱的事宁可让人多填一个数字，也不能让代码替人拍板。
	if r.CalcState != RefundCalcOK && amountFen <= 0 {
		return errRefundNeedAmount
	}
	if amountFen <= 0 {
		amountFen = r.RefundableFen
	}
	if amountFen <= 0 {
		return payUserErr("可退金额为 0（额度已用完或已过期折算为 0），请直接拒绝该申请")
	}
	// 算得出已消耗金额时，可退上限是服务端算的 RefundableFen；
	// 算不出来（NO_BATCH：充值 / 月卡 / 历史批次未回填）时没有这个上限，
	// 但**永远不许超过实付**——否则就是凭空多退钱。
	if r.CalcState == RefundCalcOK && amountFen > r.RefundableFen {
		return payUserErr("退款金额超过可退上限（可退 " + fenYuan(r.RefundableFen) + " 元）")
	}
	if amountFen > r.PaidFen {
		return payUserErr("退款金额超过实付金额（实付 " + fenYuan(r.PaidFen) + " 元）")
	}
	// 余额支付订单：钱当初是从余额里扣的，退款只能原路退回余额。
	//
	// 这类单与「在线支付」走完全相反的方向——那边是回收余额，这里是加回余额。
	// 上限仍是实付金额（r.PaidFen），前面已经校验过，这里不重复判。
	paidByBalance := a.orderPaidByBalance(r.OutTradeNo)
	// 充值类没有批次可作废，必须在事务里把未消费的充值余额收回来，
	// 所以审批前先按当前余额核对上限（事务里还会再原子校验一次）。
	// 余额支付单不能走这条：它退的是钱，不是回收钱。
	if refundNeedsClawback(r) && !paidByBalance {
		spendable, err := a.refundSpendableFen(r.UserID)
		if err != nil {
			log.Printf("refund: 查询可退余额失败 user=%d: %v", r.UserID, err)
			return errors.New("查询余额失败，请稍后重试")
		}
		if int64(amountFen) > spendable {
			return payUserErr("可退上限为未消费充值余额 " + fenYuan(int(spendable)) +
				" 元（余额已扣掉赠送部分），请调整金额或拒绝")
		}
	}
	// 只记日志不阻断：request_logs 与批次记账是两套口径（后者含跨模型倍率），
	// 偏差只能当「值得看一眼」的信号，不能当拒绝依据。
	a.refundSanityCheck(r)

	err := a.DB.Tx(func(tx *mydb.Tx) error {
		aff, _, e := tx.Exec(refundApproveSQL,
			RefundStatusApproved, amountFen, auditor, remark, r.ID, RefundStatusPending)
		if e != nil {
			return e
		}
		if aff != 1 {
			return errRefundReviewed
		}
		aff, _, e = tx.Exec(refundOrderToRefundedSQL,
			PayStatusRefunded, r.OutTradeNo, PayStatusPaid)
		if e != nil {
			return e
		}
		if aff != 1 {
			// 订单已不是 PAID（并发退款 / 状态被改）：不允许跳变，整体回滚
			return errRefundOrderUnpaid
		}
		// ① 先收货：有批次就把剩余额度作废（额度包 / 月卡）。
		//
		// 批次可能已被管理员删除：货已经没了，退款本身仍然成立，
		// 所以这里只告警不阻断（否则这笔退款永远批不了）。
		if r.BatchID > 0 {
			baff, _, e := tx.Exec(refundVoidBatchTxSQL, refundVoidMark(a.Now().Format("2006-01-02")), r.BatchID)
			if e != nil {
				return e
			}
			if baff != 1 {
				log.Printf("refund: 批次已不存在，无法作废额度 batch=%d out_trade_no=%s（需人工确认）",
					r.BatchID, r.OutTradeNo)
			}
		}
		// ② 再动钱。两条方向相反，且与「有没有批次」无关：
		//
		//	余额支付单（pay_method=balance）：钱当初从余额扣的，只能原路退回余额。
		//	  这一步**不受 BatchID 影响**——额度包退款同样要退钱，作废批次只是
		//	  把货收回，钱不会自己回来（曾写成 else-if，结果就是「包没了、钱也没了」）。
		//
		//	在线支付单：钱是平台收的，打款在线下完成，这里只做账务确认；
		//	  充值类（无批次）才需要把未消费的余额收回来。
		if paidByBalance {
			if e := refundBalanceBackInTx(tx, r.UserID, amountFen, r.OutTradeNo); e != nil {
				return e
			}
		} else if r.BatchID <= 0 {
			// 充值类：没有批次可作废，改为从余额回收；条件更新保证扣不成负数。
			if _, e := refundClawbackInTx(tx, r, amountFen); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errRefundReviewed):
			return payUserErr("该申请已被其他管理员处理，请刷新后重试")
		case errors.Is(err, errRefundOrderUnpaid):
			return payUserErr("订单当前状态不允许退款（只允许 已支付 → 已退款），请刷新后重试")
		case errors.Is(err, errRefundBalanceShort):
			return payUserErr("用户余额在审批期间发生了变化（或已被消费），请刷新后重新核对金额")
		}
		log.Printf("refund: 通过退款失败 id=%d out_trade_no=%s: %v", r.ID, r.OutTradeNo, err)
		return errors.New("审核失败，请稍后重试")
	}
	// 缓存必须在提交之后清：事务里清缓存的话，回滚后额度会以旧值重新进缓存，
	// 出现「退了钱、额度还在且再也不会失效」。
	if r.UserID > 0 {
		a.grantStore().Invalidate(r.UserID)
	}
	// 邀请返利扣回：订单已确认退款，把当初返给邀请人的 5% 收回。
	// 放在事务提交之后：扣回失败只告警，不能反过来把已经成立的退款回滚。
	a.RevokeRebateOnRefundByNo(r.OutTradeNo)
	a.auditRefundApproved(r, amountFen, auditor, remark)
	log.Printf("refund: 已通过退款 id=%d out_trade_no=%s amount_fen=%d batch=%d auditor=%s",
		r.ID, r.OutTradeNo, amountFen, r.BatchID, auditor)
	return nil
}
