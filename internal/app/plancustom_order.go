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

// ErrCustomVersion 版本标记不合法（不是三版之一）
var ErrCustomVersion = errors.New("请选择标准版、均衡版或谷价版")

// CustomVersionValid 规范化并校验版本标记
//
// 只接受四个输入：""（默认标准版）、"100"（标准版）、"50"（均衡版）、
// "0"（谷价版）。返回规范化后的值，调用方必须用返回值而不是原始入参——
// 原始入参可能是空串，而空串在快照里不便于事后区分「没传」与「标准版」。
//
// ## 为什么谷价版也放进来自定义入口（2026-12-11）
//
// 与预设谷价包同一条标定公式（CustomTokensForPay 走 PlanBaseUnitByVersion，
// 谷价版四档统一用谷价基准），否则用户绕到自定义入口就能用同样的钱买到
// 更多额度。**下单侧只负责「能下单且算对额度」**；「峰时一分都不能用」
// 的扣减约束在发货侧（usergrant 的 PeakCapped 读批次备注里的「谷价版」
// 标记），另有人做——本函数不负责也不该假装负责。
//
// ## 为什么拒绝未知值而不是回落到标准版
//
// 回落的后果是「用户选了均衡版、实际按标准版给」——少给 13%~19%，
// 而且没有任何报错。这类静默降级比直接拒单难查得多：用户只会说
// 「额度怎么少了」，而服务端日志里一切正常。
func CustomVersionValid(v string) (string, bool) {
	switch v {
	case "", "100":
		return "100", true
	case "50":
		return "50", true
	case "0":
		return "0", true
	}
	return "", false
}

// CreateCustomQuotaOrder 按自定义金额下单一份额度包
//
// 金额来自用户输入，所以它是**不可信输入**：这里不接受任何由前端算好的
// token 数，只用金额 + 档位在服务端重算一遍。前端算的那个数只用于展示。
func (a *App) CreateCustomQuotaOrder(userID, payFen, tierMask int,
	version, notifyURL, appType, payType string) (*PayOrder, error) {
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	if !CustomTierValid(tierMask) {
		return nil, ErrCustomTier
	}
	version, ok := CustomVersionValid(version)
	if !ok {
		return nil, ErrCustomVersion
	}
	if payFen < CustomMinFen() || payFen > CustomMaxFen() {
		return nil, ErrCustomAmount
	}
	// 用户档位只在这里取一次：报价与下单必须用同一个档位值，
	// 否则「页面显示付 13 元、实际扣 10 元」这类问题会偶发出现。
	userTier := a.userTierLevel(userID)
	tokens := CustomTokensForPay(payFen, tierMask, userTier, version)
	if tokens <= 0 {
		return nil, ErrCustomAmount
	}
	return a.newCustomQuotaOrder(userID, payFen, tierMask, tokens, version, notifyURL, appType, payType)
}

// CreateCustomQuotaOrderByTokens 按自定义 token 数下单一份额度包
//
// 额度由用户指定，所以金额只能**向上取整到分**（见 plan_custom.go）：
// 少给一个 token 用户会发现，多收一分钱没人会在意——方向必须选这边。
func (a *App) CreateCustomQuotaOrderByTokens(userID int, tokens int64, tierMask int,
	version, notifyURL, appType, payType string) (*PayOrder, error) {
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	if !CustomTierValid(tierMask) {
		return nil, ErrCustomTier
	}
	version, ok := CustomVersionValid(version)
	if !ok {
		return nil, ErrCustomVersion
	}
	userTier := a.userTierLevel(userID)
	payFen, ok := CustomPayForTokens(tokens, tierMask, userTier, version)
	if !ok || payFen < CustomMinFen() || payFen > CustomMaxFen() {
		return nil, ErrCustomAmount
	}
	// 用**实付金额**反算额度而不是直接用用户填的 token：
	// 金额取整后按同一公式正算，得到的就是「付款后真的会到账」的那个数。
	// 直接用用户填的数，会在取整边界上与发货值差几十个 token。
	got := CustomTokensForPay(payFen, tierMask, userTier, version)
	if got <= 0 {
		return nil, ErrCustomAmount
	}
	return a.newCustomQuotaOrder(userID, payFen, tierMask, got, version, notifyURL, appType, payType)
}

// newCustomQuotaOrder 建单（两条自定义入口共用）
//
// 与预设包的关键差别：**不扣库存**（没有商品实体），但**要写快照**
// （否则发货侧认不出这是什么货）。
func (a *App) newCustomQuotaOrder(userID, payFen, tierMask int, tokens int64,
	version, notifyURL, appType, payType string) (*PayOrder, error) {
	// 快照列不存在时**拒绝下单**，而不是降级成充值。
	//
	// 降级的后果是「用户付了钱买额度包，到账却变成余额」——钱没丢，但
	// 买到的东西完全不是他要的，且他没有任何办法自己换回来（只能找客服）。
	// 宁可现在告诉他「暂不可用」，也不要收钱发错货。
	if !a.payOrderCols().hasSnapshot {
		return nil, payUserErr("自定义额度包暂不可用，请稍后重试")
	}
	// snap.Version 必须记（2026-12-11 修正）：
	//
	// 曾经的理由是「版本决定了 tokens 这个数，发货侧只认 TokenLimit，
	// 不需要知道这个数是按哪版算的」。那个前提在引入**峰时约束**之后
	// 不成立了：谷价版/均衡版订单发货后，批次备注里的版本标记（峰时
	// 约束判据，usergrant.PeakMode）由快照版本回填——不记版本，
	// 自定义谷价包/均衡包发货后峰时约束失效，等于卖了「全时段可用」
	// 的标签却按谷价收了钱。
	//
	// 版本同时影响账单标题（customQuotaSubject，用户事后能看出买的是
	// 哪版），那是展示，这里记的是发货事实，两处都要。
	snap := &productSnapshot{
		Kind:       ProductKindQuota,
		TierMask:   tierMask,
		TokenLimit: tokens,
		// 与在售额度包一致：不过期（商品表里 quota 的 expire_days 都是 0）。
		ExpireDays: 0,
		Version:    version,
	}
	order, err := a.newPayOrderRowSnap(userID, payFen, customQuotaSubject(payFen, tierMask, version),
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
func customQuotaSubject(payFen, tierMask int, version string) string {
	// 复用 refund_fen.go 的 fenYuan（唯一的分→文案实现），不另写一份：
	// 两份格式化在「10.00 还是 10」这类细节上必然分叉。
	//
	// 均衡版必须在账单上标出来：用户买了两版同名商品之一，账单只有这一行，
	// 不标版本他事后对不上「我买的是多的那个还是少的那个」。
	ver := ""
	switch version {
	case "50":
		ver = "（均衡版）"
	case "0":
		ver = "（" + PlanVersionLabel("0") + "）" // 「谷价版」标记来自 PlanVersionLabel，避免另写字面量
	}
	return "自定义额度包·" + TierMaskName(tierMask) + ver + " " + fenYuan(payFen) + " 元"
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
