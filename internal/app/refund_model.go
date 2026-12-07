// 退款单的数据模型与状态常量（无逻辑，只有定义；2026-12-07）。
//
// 与 payorder_model.go 同样的分工：契约（状态取值、字段语义）与流程
// （申请怎么算、审核怎么落库）分开，改一个状态名不用在流程代码里翻。
package app

import "errors"

// 退款单状态（pay_refunds.status）
//
// 状态机只有三条边，全部**只从 PENDING 迁出**：
//
//	PENDING → APPROVED   审核通过：订单 PAID → REFUNDED，作废该批次剩余额度
//	PENDING → REJECTED   审核拒绝：订单不动，用户可再次申请（新单，见 idem_key）
//	（没有任何其他边：APPROVED / REJECTED 是终态，再审一次直接拒绝）
//
// 刻意不做「已通过 → 已拒绝」这类回退：通过时订单已经变成 REFUNDED、
// 批次额度已经作废，回退要连带还原三处状态，那是另一次操作的语义
// （冲正），不该伪装成「改一下审核结论」。
const (
	// RefundStatusPending 待审核（申请落库后的唯一初始状态）
	RefundStatusPending = "PENDING"
	// RefundStatusApproved 审核通过（钱已承诺退还，实际打款在线下/渠道后台）
	RefundStatusApproved = "APPROVED"
	// RefundStatusRejected 审核拒绝（订单状态不变，用户可再申请）
	RefundStatusRejected = "REJECTED"
)

// 计算状态（pay_refunds.calc_state）
//
// 只有 OK 表示「服务端算出了已消耗金额」。NO_BATCH 表示这笔订单找不到
// 对应的额度批次（自定义金额充值、档位月卡、或历史批次没回填订单号）——
// 此时**不许猜**，审核时必须由人填金额，否则只能拒绝。
const (
	RefundCalcOK      = "OK"
	RefundCalcNoBatch = "NO_BATCH"
)

// ErrRefundNotFound 退款单不存在（对外折叠成「申请不存在」）
var ErrRefundNotFound = errors.New("退款申请不存在")

// refundStatusText 退款单状态 → 中文（内部日志/备注用；对外的文案在 httpsrv 侧）
func refundStatusText(status string) string {
	switch status {
	case RefundStatusPending:
		return "待审核"
	case RefundStatusApproved:
		return "已通过"
	case RefundStatusRejected:
		return "已拒绝"
	}
	return status
}

// refundOrderStatusHint 订单状态 → 「为什么不能申请」的可读原因
//
// 只列会出现的那几种：CREATED/PAYING 是还没付，CLOSED/FAILED 是这笔单
// 从来没成过，REFUNDED 是已经退过。返回空串表示「状态本身不拦」。
func refundOrderStatusHint(status string) string {
	switch status {
	case PayStatusCreated, PayStatusPaying:
		return "该订单尚未支付，未支付订单请直接取消，不涉及退款"
	case PayStatusClosed:
		return "该订单已关闭，没有收到过款"
	case PayStatusFailed:
		return "该订单下单失败，没有收到过款"
	case PayStatusRefunded:
		return "该订单已退款，不能重复申请"
	}
	return ""
}

// PayRefund 一笔退款申请（对应 pay_refunds 一行）
//
// 金额一律是**分**；已消耗与可退都由服务端算，前端传来的任何金额都不作数。
type PayRefund struct {
	ID         int64
	IdemKey    string
	OutTradeNo string
	UserID     int
	// BatchID 关联的额度批次 id；0 = 无法自动关联（见 RefundCalcNoBatch）
	BatchID       int
	PaidFen       int // 订单实付（分）
	RequestFen    int // 用户申请金额（分）
	ConsumedFen   int // 已消耗金额（分，服务端算）
	RefundableFen int // 可退金额（分）
	// ApprovedFen 审核通过的实际退款金额（分）；未通过时为 0
	ApprovedFen int
	UsedPPM     int // 已用比例（百万分比）
	Reason      string
	Status      string
	CalcState   string
	CalcNote    string
	Auditor     string
	AuditRemark string
	ReviewedAt  string
	CreatedAt   string
	// —— 以下为联表展示字段（不落 pay_refunds，只在列表查询里带上）——
	Subject     string // 订单标题
	OrderStatus string // 订单当前状态
	Username    string
	BatchLimit  int64 // 批次额度上限（等价口径的镜像 token_limit）
	BatchUsed   int64
	BatchRemain int64 // 批次剩余（max(limit-used,0)）
	BatchExpire string
	BatchOn     int // 批次 enabled（0=已停用/已作废）
}

// refundIdemKey 生成幂等键
//
// 形状与理由见 migrate_refunds.go 文件头：键里带「第几次申请」，
// 于是同一订单的**并发重复申请**撞同一个唯一键，唯一索引只放行一个；
// 被拒绝后再次申请会得到一个新键（gen+1），不会被历史行挡住。
func refundIdemKey(outTradeNo string, gen int) string {
	return "refund:" + outTradeNo + "#" + itoa(gen)
}
