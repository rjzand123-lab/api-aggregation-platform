// 自定义额度包的下单（2026-12-08）。
//
// ## 与预设包的关系
//
// 预设包是「管理员配好的固定商品」，自定义包是「用户自己填金额或 token」。
// 两者的额度标定公式完全相同（见 plan_custom.go），差别只在：
//
//	预设包  商品表有一行 → product_id 指向它 → 发货按商品/快照
//	自定义  商品表没有行 → product_id 为 NULL → 发货按订单快照
//
// 所以自定义单必须**自带完整快照**（kind / 档位 / 额度 / 有效期），
// 否则发货侧只能按「没挂商品 = 充值」处理，钱会变成余额而不是额度包。
//
// ## 为什么不给自定义包建一行隐藏商品
//
// 那样要处理库存、上下架、管理员误删、列表污染（后台商品列表多出四条
// 「勿删」的记录）。而自定义包本质上**没有商品实体**——它是「按公式现算
// 的一份额度」，硬塞进商品表等于给一次性数据建永久主数据。
package app

import "errors"

// ErrCustomTier 档位不合法（不是四档之一）
var ErrCustomTier = errors.New("请选择要购买的档位（初级 / 中级 / 高级 / 最高）")

// ErrCustomAmount 自定义金额/token 不合法
var ErrCustomAmount = errors.New("金额或额度超出允许范围")

// CreateCustomQuotaOrder 按自定义金额下单一份额度包
//
// 金额来自用户输入，所以它是**不可信输入**：这里不接受任何由前端算好的
// token 数，只用金额 + 档位在服务端重算一遍。前端算的那个数只用于展示。
func (a *App) CreateCustomQuotaOrder(userID, payFen, tierMask int,
	notifyURL, appType, payType string) (*PayOrder, error) {
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	if !CustomTierValid(tierMask) {
		return nil, ErrCustomTier
	}
	if payFen < CustomMinFen || payFen > CustomMaxFen {
		return nil, ErrCustomAmount
	}
	// 用户档位只在这里取一次：报价与下单必须用同一个档位值，
	// 否则「页面显示付 13 元、实际扣 10 元」这类问题会偶发出现。
	userTier := a.userTierLevel(userID)
	tokens := CustomTokensForPay(payFen, tierMask, userTier)
	if tokens <= 0 {
		return nil, ErrCustomAmount
	}
	return a.newCustomQuotaOrder(userID, payFen, tierMask, tokens, notifyURL, appType, payType)
}

// CreateCustomQuotaOrderByTokens 按自定义 token 数下单一份额度包
//
// 额度由用户指定，所以金额只能**向上取整到分**（见 plan_custom.go）：
// 少给一个 token 用户会发现，多收一分钱没人会在意——方向必须选这边。
func (a *App) CreateCustomQuotaOrderByTokens(userID int, tokens int64, tierMask int,
	notifyURL, appType, payType string) (*PayOrder, error) {
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	if !CustomTierValid(tierMask) {
		return nil, ErrCustomTier
	}
	userTier := a.userTierLevel(userID)
	payFen, ok := CustomPayForTokens(tokens, tierMask, userTier)
	if !ok || payFen < CustomMinFen || payFen > CustomMaxFen {
		return nil, ErrCustomAmount
	}
	// 用**实付金额**反算额度而不是直接用用户填的 token：
	// 金额取整后按同一公式正算，得到的就是「付款后真的会到账」的那个数。
	// 直接用用户填的数，会在取整边界上与发货值差几十个 token。
	got := CustomTokensForPay(payFen, tierMask, userTier)
	if got <= 0 {
		return nil, ErrCustomAmount
	}
	return a.newCustomQuotaOrder(userID, payFen, tierMask, got, notifyURL, appType, payType)
}

// newCustomQuotaOrder 建单（两条自定义入口共用）
//
// 与预设包的关键差别：**不扣库存**（没有商品实体），但**要写快照**
// （否则发货侧认不出这是什么货）。
func (a *App) newCustomQuotaOrder(userID, payFen, tierMask int, tokens int64,
	notifyURL, appType, payType string) (*PayOrder, error) {
	// 快照列不存在时**拒绝下单**，而不是降级成充值。
	//
	// 降级的后果是「用户付了钱买额度包，到账却变成余额」——钱没丢，但
	// 买到的东西完全不是他要的，且他没有任何办法自己换回来（只能找客服）。
	// 宁可现在告诉他「暂不可用」，也不要收钱发错货。
	if !a.payOrderCols().hasSnapshot {
		return nil, payUserErr("自定义额度包暂不可用，请稍后重试")
	}
	snap := &productSnapshot{
		Kind:       ProductKindQuota,
		TierMask:   tierMask,
		TokenLimit: tokens,
		// 与在售额度包一致：不过期（商品表里 quota 的 expire_days 都是 0）。
		ExpireDays: 0,
	}
	order, err := a.newPayOrderRowSnap(userID, payFen, customQuotaSubject(payFen, tierMask),
		"", snap)
	if err != nil {
		return nil, err
	}
	order.PayType = payType
	if err := a.requestPayOrder(order, notifyURL, appType); err != nil {
		// 自定义单没有库存要还，但必须把失败传出去：
		// 吞掉它会让用户停在「下单中…」，而平台那边可能已经有单了。
		return nil, err
	}
	return order, nil
}

// customQuotaSubject 订单标题（会出现在支付平台收银台与用户账单上）
//
// 必须能一眼看出「买的是哪一档、多少钱」：用户付完款后账单上只有这一行字，
// 写成「余额充值」会让他以为自己充错了。
func customQuotaSubject(payFen, tierMask int) string {
	// 复用 refund_fen.go 的 fenYuan（唯一的分→文案实现），不另写一份：
	// 两份格式化在「10.00 还是 10」这类细节上必然分叉。
	return "自定义额度包·" + TierMaskName(tierMask) + " " + fenYuan(payFen) + " 元"
}

// TierMaskName 档位掩码 → 中文名（用户可见文案的唯一定义点）
//
// 前后端都要用（前端 TAB 名、订单标题、后台列表）。放在 app 里导出，
// 避免前端再抄一份——两处文案不一致时，用户会在账单上看到一个陌生的档位名。
func TierMaskName(tierMask int) string {
	switch SingleTierMask(tierMask) {
	case 1:
		return "初级"
	case 2:
		return "中级"
	case 4:
		return "高级"
	case 8:
		return "最高"
	}
	return "初级"
}
