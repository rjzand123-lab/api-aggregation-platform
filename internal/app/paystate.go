// 支付订单的状态机判定（纯函数，不碰数据库、不碰网络）。
//
// 为什么把这段判断从 paynotify.go 里抽出来单独成文件：
//
//	「这笔钱该不该入账」是整个支付对接里唯一会算错的地方，而它原先混在
//	「调平台查单 + 写库 + 加余额」的流程中间——既没法单测，也没法一眼看全
//	所有分支。抽成纯函数后，状态机可以在单测里穷举，主流程只负责按结论执行。
//
// 状态与判据（平台状态表 + 我方入账语义）：
//
//	平台 status != PAID        → 不入账（只有 PAID 代表钱到账）
//	金额不等                   → 拒绝并告警（绝不允许「差不多」就入账）
//	本地 CREATED + 平台 PAID   → 入账（唯一正常路径）
//	本地 PAID / REFUNDED       → 跳过（已经入过账，重复回调走这里）
//	本地 CLOSED / FAILED + PAID→ 人工核对（平台说收了钱，我方却已放弃这笔单）
//
// 最后一条刻意不做自动入账：本地标 CLOSED/FAILED 说明我方主动放弃过这笔单，
// 此时平台仍报 PAID 往往意味着「用户付了钱但我们已经不再跟踪」，
// 自动加钱可能重复（例如之前已按别的路径补过），必须留痕给人看。
package app

import "log"

// 入账判定结论
const (
	payDecisionSettle = "settle" // 可以入账
	payDecisionSkip   = "skip"   // 无需动作（未支付 / 已入过账）
	payDecisionManual = "manual" // 平台说已付但本地非 CREATED：需人工核对
	payDecisionReject = "reject" // 金额不符：拒绝
)

// paySettleDecision 纯决策：这次查单结果该怎么处理
//
// 参数全部是「已从外部取回的事实」，函数本身不产生任何副作用，
// 因此可以在单测里穷举全部状态组合。
func paySettleDecision(localStatus string, orderAmount int, platformStatus string, platformAmount int) string {
	// 金额先比：金额不对说明报文与订单对不上，任何情况下都不能入账
	if orderAmount != platformAmount {
		return payDecisionReject
	}
	if platformStatus != PayStatusPaid {
		return payDecisionSkip
	}
	switch localStatus {
	case PayStatusCreated:
		return payDecisionSettle
	case PayStatusPaid, PayStatusRefunded:
		// 重复回调 / 重复轮询的正常归宿：已经入过账，回 success 让平台别再重试
		return payDecisionSkip
	default:
		// CLOSED / FAILED / 未知状态：平台说收了钱，但我方已放弃这笔单
		return payDecisionManual
	}
}

// applyPayDecision 按决策执行（只有 settle 会真正写库加钱）
func (a *App) applyPayDecision(decision string, order *PayOrder, platformOrderNo string) error {
	switch decision {
	case payDecisionSettle:
		return a.settlePaidOrder(order, platformOrderNo)
	case payDecisionSkip:
		return nil
	case payDecisionManual:
		log.Printf("pay: 平台已支付但本地状态为 %s，需人工核对 out_trade_no=%s amount_fen=%d",
			order.Status, order.OutTradeNo, order.Amount)
		// 对平台而言这不是「失败」：钱确实收到了，让它别重试，人来看
		return nil
	default:
		log.Printf("pay: 查单金额与订单不一致 out_trade_no=%s 订单=%d，已拒绝",
			order.OutTradeNo, order.Amount)
		return errPayAmountMismatch
	}
}
