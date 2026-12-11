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

	"aiapigo/internal/mydb"
)

// payOrderSchema 新列的存在性（true = 可以读写快照与状态列）
type payOrderSchema struct {
	hasSnapshot bool
	hasStock    bool
	hasReview   bool
	// hasSnapParts 分项额度快照三列（snap_tokens_hit/miss/out）
	//
	// 与 hasSnapshot 分开探测：快照那四列是 2026-12-06 上午加的，分项三列
	// 是同日晚上加的，线上完全可能「四列已加、三列还没加上」。合成一个
	// 布尔会让 INSERT 引用到不存在的列 → 1054 → **所有下单失败**。
	hasSnapParts bool
	// hasSnapVersion 版本快照列（snap_version）
	//
	// 与 hasSnapshot 分开探测：这列是 2026-12-11 加的，线上必然存在
	// 「快照主体已加、版本列还没加上」的窗口。合成一个布尔会让
	// **所有下单**在 INSERT 时引用不存在的列 → 1054。
	hasSnapVersion bool
	// hasBalancePay 余额支付两列（pay_method / balance_idem）
	//
	// 与快照列分开探测，理由同上：这两列是 2026-12-08 加的，线上必然存在
	// 「快照列已加、余额支付列还没加上」的窗口。合成一个布尔会让
	// **所有下单**（含在线支付）在 INSERT 时引用不存在的列 → 1054。
	hasBalancePay bool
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
		hasSnapshot:    a.columnExists("pay_orders", "product_kind"),
		hasStock:       a.columnExists("pay_orders", "stock_state"),
		hasReview:      a.columnExists("pay_orders", "review_state"),
		hasSnapParts:   a.columnExists("pay_orders", "snap_tokens_hit"),
		hasSnapVersion: a.columnExists("pay_orders", "snap_version"),
		hasBalancePay:  a.columnExists("pay_orders", "balance_idem"),
	}
	payOrderSchemaVal = v
	payOrderSchemaAt = a.Now()
	return v
}

// PayOrderSchemaHasBalancePay pay_orders 是否已有余额支付两列
//
// 导出给 httpsrv：订单列表要按支付方式展示「钱退到哪里」，但迁移窗口内
// SELECT 一个不存在的列会让**整个列表**报错（不是少一列，是查询失败）。
func (a *App) PayOrderSchemaHasBalancePay() bool { return a.payOrderCols().hasBalancePay }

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
//
// 列集合按探测结果分三段拼接，而不是维护三份完整语句：每加一列都要写
// 一遍 12 列的 SQL，漏一处就是「下单失败」级别的故障，且没人会逐字比对。
func (a *App) insertPayOrder(order *PayOrder, productID string, stockState string, snap *productSnapshot) error {
	cols, args := buildPayOrderInsert(a.payOrderCols(), order, productID, stockState, snap)
	_, _, err := a.DB.Exec(
		"INSERT INTO pay_orders ("+cols+") VALUES ("+sqlPlaceholders(len(args))+")", args...)
	return err
}

// insertPayOrderTx 事务内写订单行（列降级规则与 insertPayOrder 完全同源）
//
// 必须走同一个 buildPayOrderInsert：余额支付是「扣钱 + 落单」一个事务，
// 若这里另拼一份列清单，加列时两处必然漂移，而漂移的表现是某条路径下单失败。
func insertPayOrderTx(tx *mydb.Tx, a *App, order *PayOrder, productID string, stockState string, snap *productSnapshot) error {
	cols, args := buildPayOrderInsert(a.payOrderCols(), order, productID, stockState, snap)
	_, _, err := tx.Exec(
		"INSERT INTO pay_orders ("+cols+") VALUES ("+sqlPlaceholders(len(args))+")", args...)
	return err
}

// buildPayOrderInsert 按列是否存在拼出 INSERT 的列清单与参数
//
// 从 insertPayOrder 里抽出来是因为它现在有两个执行者（普通连接 / 事务），
// 而列降级的判据只该有一份。
func buildPayOrderInsert(schema payOrderSchema, order *PayOrder, productID string, stockState string, snap *productSnapshot) (string, []any) {
	cols := "out_trade_no, user_id, amount, subject, product_id, status, expire_at"
	// expire_at 走 nilIfEmpty：余额支付单当场结清、没有「过期不可支付」这一步，
	// 传空串会被 MySQL 严格模式判成 Incorrect datetime value（实测 1292），
	// 于是这一类单**一张都建不出来**。
	args := []any{order.OutTradeNo, order.UserID, order.Amount, order.Subject,
		nilIfEmpty(productID), order.Status, nilIfEmpty(order.ExpireAt)}
	if schema.hasStock {
		cols += ", stock_state"
		// stock_state 是 NOT NULL 列，绝不能写 NULL（见 newPayOrderRowSnap 的注释）
		args = append(args, stockState)
	}
	// 快照整体为空时写 NULL：那表示「这单没有商品」（自定义金额充值），
	// 发货侧据 product_kind IS NULL 判定为历史单/无商品。
	var kind, tier, tok, exp any
	var hit, miss, out any
	if snap != nil {
		kind, tier, tok, exp = snap.Kind, snap.TierMask, snap.TokenLimit, snap.ExpireDays
		hit, miss, out = snap.TokensHit, snap.TokensMiss, snap.TokensOut
	}
	if schema.hasSnapshot {
		cols += ", product_kind, snap_tier_mask, snap_token_limit, snap_expire_days"
		args = append(args, kind, tier, tok, exp)
	}
	// 分项快照必须在「快照主体可写」的前提下才写：只有分项三列而没有
	// product_kind 时，读侧判不出 HasSnapshot，写进去的分项额度永远读不回来，
	// 反而让人误以为快照已生效。宁可整块不写，与加列前行为一致。
	if schema.hasSnapshot && schema.hasSnapParts {
		cols += ", snap_tokens_hit, snap_tokens_miss, snap_tokens_out"
		args = append(args, hit, miss, out)
	}
	// 版本快照（2026-12-11）：与分项三列同一逻辑——快照主体可写、且版本列
	// 存在才写。NULL = 历史单或旧逻辑下的订单（发货按回查商品，备注里
	// 自然带版本标记，行为不变）。
	var ver any
	if snap != nil {
		ver = nilIfEmpty(snap.Version)
	}
	if schema.hasSnapshot && schema.hasSnapVersion {
		cols += ", snap_version"
		args = append(args, ver)
	}
	// 余额支付两列（2026-12-08）：只在列存在时写。
	//
	// 空串表示「在线支付」，与历史行（默认值 ''）一致，所以降级路径
	// 不写这两列也不会让存量数据产生第二种含义。
	if schema.hasBalancePay {
		cols += ", pay_method, balance_idem"
		args = append(args, order.PayMethod, nilIfEmpty(order.BalanceIdem))
	}
	return cols, args
}

// sqlPlaceholders 生成 n 个逗号分隔的 ? 占位符
//
// 存在的理由只有一个：INSERT 的列集合是按「列是否存在」动态拼的，
// 值个数必须与列个数逐一对齐。手写三份不同长度的 "?,?,?..." 时，
// 加一列漏改一处就是参数个数不匹配，下单直接报错。
func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*2)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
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
	// 同上：分项列只在快照主体可读时才有意义（读侧靠 product_kind 判 HasSnapshot）
	if schema.hasSnapshot && schema.hasSnapParts {
		cols += ", snap_tokens_hit, snap_tokens_miss, snap_tokens_out"
	}
	if schema.hasSnapshot && schema.hasSnapVersion {
		cols += ", snap_version"
	}
	if schema.hasReview {
		cols += ", review_state"
	}
	if schema.hasStock {
		cols += ", stock_state"
	}
	if schema.hasBalancePay {
		cols += ", pay_method"
	}
	return a.DB.QueryRow(cols+" FROM pay_orders WHERE out_trade_no = ? LIMIT 1", outTradeNo)
}
