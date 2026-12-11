// 按商品建单：把「买货」接进既有的支付建单流程。
//
// 为什么单独一个文件而不是塞进 payorder.go：那个文件已经 190 行，
// 再放这一支会撞 240 行死线。更实际的理由是职责——payorder.go 管的是
// 「怎么跟平台打交道」（落库、调平台、回填、失败标记），本文件管的是
// 「买的是哪件货、货够不够、扣了要不要还」。两者的失败面完全不同：
// 前者怕平台抖动，后者怕超卖。
package app

import (
	"errors"
	"log"
)

// CreatePayOrderWithProduct 按商品建单：查商品 → 校验上架与库存 → 原子扣减 → 建单
//
// ## 为什么扣库存要早于调平台
//
// 一旦平台下单成功、用户拿到二维码，这份库存就已经「被承诺」出去了。
// 反过来先调平台再扣库存的话，扣减失败（刚好被别人买走）就得去平台撤单，
// 而撤单接口的失败面比建单还大。所以顺序是：先占住货，再让人付钱。
//
// ## 扣了库存但建单失败怎么办
//
// 必须还回去，否则一次平台抖动就永久吃掉一份库存（而且没人会发现）。
// 归还走 ProductReturnStock（带 sold > 0 条件，重复归还不会凭空加货）。
//
// ## 为什么价格取自商品而不接受前端传的金额
//
// 前端传的金额是**不可信输入**。若按它建单，攻击者可以把 500 元的商品
// 改成 1 分钱下单——而支付平台只校验「实付 = 我方订单金额」，
// 整个链路都会认为这笔交易是对的。价格只能来自数据库。
func (a *App) CreatePayOrderWithProduct(userID, productID int, notifyURL string) (*PayOrder, error) {
	return a.CreatePayOrderWithProductDevice(userID, productID, notifyURL, "")
}

// CreatePayOrderWithProductDevice 按商品建单并指定付款人设备（pc / mobile）
//
// 设备只影响「平台用哪个支付产品」（电脑网站支付 / 手机网站支付），
// 不影响价格、库存与发货——因此它与 CreatePayOrderWithProduct 共用同一套
// 扣库存与定价逻辑，只是把 appType 透传下去。
func (a *App) CreatePayOrderWithProductDevice(userID, productID int, notifyURL, appType string) (*PayOrder, error) {
	return a.CreatePayOrderWithProductFull(userID, productID, notifyURL, appType, "")
}

// CreatePayOrderWithProductFull 按商品建单的完整入口（设备 + 支付方式都可指定）
func (a *App) CreatePayOrderWithProductFull(userID, productID int, notifyURL, appType, payType string) (*PayOrder, error) {
	product, err := a.ProductByID(productID)
	if err != nil {
		return nil, err
	}
	if product == nil || product.Enabled != 1 {
		return nil, ErrProductGone
	}
	// ## 所有商品一律锁定库存（2026-12-05 改回）
	//
	// 2026-12-04 曾让 topup 跳过库存，理由是「充值没有份数概念，不该
	// 因为管理员忘补货就没人能充值」。但那样留下一个真实的超卖口子：
	//
	//	10 份库存 → 甲下单不付款（未占库存）→ 乙~癸 10 人付款买走 10 份
	//	→ 甲这时付款成功 → 11 个人都付了钱，货只有 10 份
	//
	// 根因是「未付款的订单不占货」。所以现在下单即扣减，无论 kind：
	// 甲下单的那一刻就锁住 1 份，乙~癸只剩 9 份可买；甲若最终不付，
	// 订单过期（见 productexpire.go）再把这份还回货架。
	//
	// 代价是 topup 也需要管理员补货。这是有意接受的：宁可让管理员点一次
	// 「补货」，也不能出现「收了 11 份钱只有 10 份货」。
	//
	// 扣库存放在标题校验之前：标题由商品名生成，不可能为空，
	// 而「有没有货」是这个接口最可能失败的地方，越早失败代价越小。
	affected, err := a.ProductTakeStock(product.ID)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrProductSoldOut
	}
	// 实付价按**用户档位**调整（2026-12-05）：同一个额度包，初级用户买
	// 「最高档包」要付跨 3 档的价（×2.0），最高档用户买就是原价。
	// 理由见 productprice.go 文件头：这与他按量付费调最高档要多付的倍率
	// 是同一件事，价格理应一致，否则「买包」比「直接调」还便宜，
	// 等于用买包绕开跨档加价。
	//
	// 价格仍然**只来自数据库 + 服务端计算**，不接受前端传的金额
	// （见本文件头的安全说明）。
	payAmount := a.ProductPriceFor(userID, product)
	// 订单标题用商品名：它会出现在支付平台的收银台与用户账单上，
	// 「高级月卡」比「余额充值」更能让用户确认自己买对了东西
	order, err := a.newPayOrderRowSnap(userID, payAmount, product.Name,
		Itoa(product.ID), productSnapshotOf(product))
	if err == nil {
		order.PayType = payType
	}
	if err != nil {
		// 建单失败必须把刚占的库存还回去，否则这份货永远卡在「已售出」状态
		a.ProductReturnStock(product.ID)
		return nil, err
	}
	if err := a.requestPayOrder(order, notifyURL, appType); err != nil {
		// 只有「确定失败」才归还库存（2026-12-06）
		//
		// 平台明确拒绝 → 平台侧没有这笔单，货该还回去重新可售。
		// 网络超时/响应丢失 → 平台**可能已经建单**，用户手里的二维码
		// 也许还能付；此时若归还库存，就会出现「付了钱、货已还」的错位。
		// 这类单保持 CREATED 与库存占用，交给定时查单与超时关单收敛。
		var uncertain *payCreateUncertainError
		if errors.As(err, &uncertain) {
			log.Printf("pay: 下单结果不确定，保留库存与订单 out_trade_no=%s product_id=%d",
				order.OutTradeNo, product.ID)
			return nil, err
		}
		if !a.ProductReleaseOrderStock(int(order.ID), product.ID) {
			log.Printf("pay: 建单失败归还库存未生效 out_trade_no=%s product_id=%d",
				order.OutTradeNo, product.ID)
		}
		return nil, err
	}
	return order, nil
}

// productSnapshotOf 把商品的「决定发什么货」的字段抄成下单快照
//
// 单独成函数而不是内联在调用点：快照字段每加一个都必须进这里，
// 而内联写法没有任何地方能钉住「这个字段漏了」。测试直接断言本函数
// （见 product_parts_test.go），加字段时漏改会立刻报红。
//
// 分项额度（2026-12-06）尤其容易漏：漏了不会报错，只会让「下单分项包 →
// 付款前商品被改回历史包」这条路径发错口径的货。
func productSnapshotOf(p *Product) *productSnapshot {
	if p == nil {
		return nil
	}
	return &productSnapshot{
		Kind:       p.Kind,
		TierMask:   p.TierMask,
		TokenLimit: p.TokenLimit,
		TokensHit:  p.TokensHit,
		TokensMiss: p.TokensMiss,
		TokensOut:  p.TokensOut,
		ExpireDays: p.ExpireDays,
		// 版本快照（2026-12-11）：发货重建的 Product 没有 Remark，
		// 批次备注里的版本标记由它回填（见 productdeliver_snapshot.go）。
		Version: PlanVersionOf(p),
	}
}

// nilIfEmpty 空串写 NULL（pay_orders.product_id 是「预留位」，空串会污染查询）
//
// 超时归还的扫描条件里有 product_id 判断，NULL 与空串在 SQL 里语义不同
// （NULL 不参与比较），统一写 NULL 才不会让「没挂商品」的单被误判。
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
