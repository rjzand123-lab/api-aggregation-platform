// pay_orders 新列的存在性探测与降级（2026-12-06）。
//
// ## 为什么需要这一层
//
// 2026-12-06 给 pay_orders 加了 6 列（商品快照 4 列 + stock_state +
// review_state），用于「按快照发货」与「库存只还一次」。但项目迁移是
// **单条失败仅告警、不阻断启动**（见 migrate_part3.go），所以线上完全
// 可能出现「代码已是新版、列还没加上」的窗口——比如某列 ALTER 超时、
// 或迁移被跳过。
//
// 那个窗口里如果 INSERT/SELECT 无条件引用新列，后果是灾难性的：
//
//	INSERT 失败 → **所有下单失败**（用户买不了任何东西）
//	SELECT 失败 → PayOrderByNo 返回 nil → **所有订单查询失效**
//	             （回调、查单、发货、关单全部当成「订单不存在」）
//
// 前者是客诉，后者是资损（回调找不到订单，钱收了不发货）。
//
// ## 降级策略
//
//	有列   → 写/读快照，行为与设计一致
//	无列   → 退回旧 INSERT/SELECT：丢快照（发货按当前商品配置，与历史
//	         行为一致），但**下单与查单都正常工作**
//
// 探测结果缓存 60 秒：每次下单查 information_schema 太贵，而迁移窗口
// 以分钟计，60 秒足够让它自愈，也不至于让一次误判长期固化。
package app

import (
	"sync"
	"time"
)

// payOrderSchema 新列的存在性（true = 可以读写快照与状态列）
type payOrderSchema struct {
	hasSnapshot bool
	hasStock    bool
	hasReview   bool
}

// 探测结果缓存
var (
	payOrderSchemaMu   sync.Mutex
	payOrderSchemaVal  payOrderSchema
	payOrderSchemaAt   time.Time
	payOrderSchemaLife = 60 * time.Second
)

// payOrderCols 返回 pay_orders 新列是否存在（带 60 秒缓存）
//
// 探测失败一律当「不存在」：退回旧语句只丢快照，而按新列硬写会让下单
// 直接失败——两者代价差一个数量级，方向必须选保守的那边。
func (a *App) payOrderCols() payOrderSchema {
	payOrderSchemaMu.Lock()
	defer payOrderSchemaMu.Unlock()
	if !payOrderSchemaAt.IsZero() && a.Now().Sub(payOrderSchemaAt) < payOrderSchemaLife {
		return payOrderSchemaVal
	}
	// DB 未就绪（安装向导/单测）：按「无新列」处理，绝不 panic
	if a == nil || a.DB == nil {
		return payOrderSchema{}
	}
	v := payOrderSchema{
		hasSnapshot: a.columnExists("pay_orders", "product_kind"),
		hasStock:    a.columnExists("pay_orders", "stock_state"),
		hasReview:   a.columnExists("pay_orders", "review_state"),
	}
	payOrderSchemaVal = v
	payOrderSchemaAt = a.Now()
	return v
}

// resetPayOrderColsCache 清空探测缓存（迁移跑完后可立即生效 / 测试用）
func (a *App) resetPayOrderColsCache() {
	payOrderSchemaMu.Lock()
	payOrderSchemaAt = time.Time{}
	payOrderSchemaMu.Unlock()
}
// ---------------------------------------------------------------- 列降级

// insertPayOrder 写入订单行（按新列是否存在自动降级）
//
// ## 为什么必须降级而不是「等迁移跑完」
//
// 迁移是「单条失败仅告警、不阻断启动」（migrate_part3.go），所以线上
// 存在「代码已是新版、列还没加上」的窗口。那个窗口里无条件写新列会让
// INSERT 报 1054 → **所有下单失败**，用户买不了任何东西。
//
// 降级只丢快照（发货退回按当前商品配置，与加列前的行为一致），
// 下单本身照常工作。代价与收益完全不对等，方向必须选能下单的那边。
func (a *App) insertPayOrder(order *PayOrder, productID string, stockState, kindCol, tierCol, tokenCol, expCol any) error {
	schema := a.payOrderCols()
	if schema.hasSnapshot || schema.hasStock {
		_, _, err := a.DB.Exec(
			"INSERT INTO pay_orders (out_trade_no, user_id, amount, subject, product_id, status, expire_at, "+
				"stock_state, product_kind, snap_tier_mask, snap_token_limit, snap_expire_days) "+
				"VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
			order.OutTradeNo, order.UserID, order.Amount, order.Subject,
			nilIfEmpty(productID), order.Status, order.ExpireAt,
			stockState, kindCol, tierCol, tokenCol, expCol)
		return err
	}
	// 旧列集合：与加列前的语句逐字一致
	_, _, err := a.DB.Exec(
		"INSERT INTO pay_orders (out_trade_no, user_id, amount, subject, product_id, status, expire_at) "+
			"VALUES (?,?,?,?,?,?,?)",
		order.OutTradeNo, order.UserID, order.Amount, order.Subject,
		nilIfEmpty(productID), order.Status, order.ExpireAt)
	return err
}

// selectPayOrderByNo 读订单行（按新列是否存在自动降级）
//
// ## 为什么读也要降级（比写更要紧）
//
// PayOrderByNo 读不到行时返回 (nil, nil)，调用方一律当成「订单不存在」：
// 回调找不到订单 → 钱收了不发货；查单找不到 → 超时关单不执行。
// 也就是说缺列时**不是报错，而是静默地把每笔单当成不存在**，
// 这正是最危险的失败形态。
//
// 降级后旧列照读，快照字段留空（HasSnapshot=false），发货自动回退到
// 「按当前商品配置」——与历史订单的处理完全一致。
func (a *App) selectPayOrderByNo(outTradeNo string) (map[string]any, error) {
	const base = "SELECT id, out_trade_no, order_no, user_id, amount, pay_amount, subject, status, pay_url, product_id"
	schema := a.payOrderCols()
	cols := base
	if schema.hasSnapshot {
		cols += ", product_kind, snap_tier_mask, snap_token_limit, snap_expire_days"
	}
	if schema.hasReview {
		cols += ", review_state"
	}
	if schema.hasStock {
		cols += ", stock_state"
	}
	return a.DB.QueryRow(cols+" FROM pay_orders WHERE out_trade_no = ? LIMIT 1", outTradeNo)
}
