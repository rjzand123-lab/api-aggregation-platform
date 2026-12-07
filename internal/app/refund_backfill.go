// 历史额度批次的订单号回填（从 refund_batch.go 按职责拆出，2026-12-07）。
//
// 拆的理由：refund_batch.go 管的是「退款时怎么找到/作废某个批次」（在线路径，
// 每次退款都要跑），本文件管的是「上线那一刻把历史数据补齐」（一次性启动路径）。
// 两者的失败代价也完全不同——回填认错单会留下错的关联，而在线查询认错单
// 会直接算出错的退款金额，审查时关注点不同。
package app

import (
	"log"
	"strings"
)

// RefundBackfillBatchOrderNo 给历史批次回填订单号（幂等，启动时跑一次）
//
// ## 为什么按 remark + 商品 id 回填，而不是按时间窗猜
//
// 批次的 remark 是发货时写的（见 productdeliver_level.go 的 grantRemarkOf），
// 形状固定为「订单 YQ... 购买商品#12「中级包」」，其中的商品 id 是确定的。
// 于是「同一用户 + 同一商品 + 批次创建之前最近的一笔已支付订单」几乎不可能
// 认错；匹配不到就**留 NULL**，让审核人自己指定（宁可人工，也不猜——
// 猜错等于拿别人的订单去折算这笔钱）。
//
// 每次最多处理 500 行：这是启动路径，不能因为某天数据量大就把启动拖成分钟级。
// 剩下的下次启动继续，函数本身幂等（只填 NULL/空串）。
func (a *App) RefundBackfillBatchOrderNo() int {
	if a == nil || a.DB == nil || !a.refundBatchHasOrderNo() {
		return 0
	}
	rows, err := a.DB.Query(
		"SELECT id, user_id, remark, DATE_FORMAT(created_at, '%Y-%m-%d %H:%i:%s') AS created_at " +
			"FROM user_extra_grant_batches " +
			"WHERE (order_no IS NULL OR order_no = '') AND remark LIKE '%购买商品#%' " +
			"ORDER BY id ASC LIMIT 500")
	if err != nil || len(rows) == 0 {
		return 0
	}
	filled := 0
	for _, row := range rows {
		pid := ProductIDFromGrantRemark(strOf(row, "remark"))
		if pid <= 0 {
			continue
		}
		uid := intOf(row, "user_id")
		batchAt := strOf(row, "created_at")
		// 订单先建后发货，所以「订单创建时间 <= 批次创建时间」一定成立；
		// 反过来限定可以避免把「同一商品第二次购买」的订单错配到旧批次上。
		order, e := a.DB.QueryRow(
			"SELECT out_trade_no FROM pay_orders "+
				"WHERE user_id = ? AND product_id = ? AND status IN (?, ?) AND created_at <= ? "+
				"ORDER BY id DESC LIMIT 1",
			uid, itoa(pid), PayStatusPaid, PayStatusRefunded, batchAt)
		if e != nil || order == nil {
			continue
		}
		no := strOf(order, "out_trade_no")
		if no == "" {
			continue
		}
		// 条件里重复写 order_no 判空：并发两次启动时后到的那次不覆盖先到的
		aff, _, e := a.DB.Exec(
			"UPDATE user_extra_grant_batches SET order_no = ? "+
				"WHERE id = ? AND (order_no IS NULL OR order_no = '')", no, intOf(row, "id"))
		if e == nil && aff > 0 {
			filled++
		}
	}
	if filled > 0 {
		log.Printf("refund: 历史额度批次已回填订单号 %d 条（其余匹配不到，退款时需人工指定）", filled)
	}
	return filled
}

// ProductIDFromGrantRemark 从批次备注里解析商品 id（解析不出返回 0）
//
// 备注形状：「订单 YQ20261207... 购买商品#12「中级包」」。只认「购买商品#」
// 之后紧跟的数字串，不认备注里其它位置的数字（订单号里也有数字）。
//
// 纯函数：不查库、不依赖时间，可以直接单测（见 refund_batch_test.go）。
func ProductIDFromGrantRemark(remark string) int {
	const mark = "购买商品#"
	i := strings.Index(remark, mark)
	if i < 0 {
		return 0
	}
	rest := remark[i+len(mark):]
	n, digits := 0, 0
	for _, c := range rest {
		if c < '0' || c > '9' {
			break
		}
		// 商品 id 是 int(10) unsigned，超过 9 位一定是解析错了
		if digits >= 9 {
			return 0
		}
		n = n*10 + int(c-'0')
		digits++
	}
	if digits == 0 {
		return 0
	}
	return n
}
