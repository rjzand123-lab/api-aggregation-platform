// 支付金额的校验规则（2026-12-05 从 payorder_model.go 拆出）。
//
// ## 为什么单独一个文件
//
// 拆出前 payorder_model.go 是 209 行（超 200 目标线），而它的职责本应是
// 「只放定义」（状态常量、金额常量、订单结构体）。三个校验函数是**逻辑**
// 不是定义，混在一起会让那个文件同时承担「对外契约」与「校验规则」——
// 契约变更（加一个状态）与规则变更（改一个下限）的审查关注点完全不同。
//
// ## 三个函数的分工（这里是全站金额下限的唯一真相）
//
//	ValidatePayAmount     入口校验：用户在充值卡里填的金额 → 下限 1 元
//	ValidateProductPrice  入口校验：管理员在商品表单里填的价格 → 下限 0.01 元
//	validateOrderAmount   建单时的权威校验：按「这笔单是什么」选上面之一
//
// 前两个是「提前判一次」，好处是用户手滑输错金额不会被计进下单限速
// （限速是给「反复打外部平台」准备的）。第三个才是真正把关的，
// 它在落库之前执行，任何绕过前端的调用都过不去。
package app

// ValidatePayAmount 校验**自助充值**的下单金额（分）
//
// 导出给 httpsrv 用：处理器需要在**调用建单之前**先判一次，这样「用户手滑
// 输错金额」不会被计进下单限速（限速是给「反复打外部平台」准备的，
// 不该因为参数错把正常用户锁 15 分钟）。真正的权威校验仍在建单里，
// 这里只是提前一次同样的判断，两处共用同一组常量，不会漂移。
//
// 商品价格走 ValidateProductPrice（下限 0.01 元），不要用本函数——
// 那会把测试包挡在 1 元门外。
func ValidatePayAmount(amount int) error {
	if amount < PayMinTopupAmount || amount > payMaxAmount {
		return payUserErr("金额超出允许范围")
	}
	return nil
}

// ValidateProductPrice 校验商品价格（分）
//
// 下限 0.01 元而不是 1 元：允许管理员建「测试包」验证整条支付链路，
// 不必为此付真钱。上限与充值共用 payMaxAmount（防手滑多打几个零）。
//
// 文案刻意区分「价格」与「金额」：管理员在商品表单里看到「价格超出允许范围」
// 才知道改的是哪个字段。
func ValidateProductPrice(priceFen int) error {
	if priceFen < PayMinProductAmount || priceFen > payMaxAmount {
		return payUserErr("商品价格超出允许范围（0.01 ~ 50000 元）")
	}
	return nil
}

// validateOrderAmount 建单时的金额校验，按「这笔单是什么」选下限
//
// 与 ValidatePayAmount / ValidateProductPrice 的区别：那两个是**入口校验**
// （用户填金额 / 管理员填价格时先判一次，好在限速计数之前挡掉参数错），
// 本函数是**建单时的权威校验**，它只知道「金额」和「是不是商品单」。
//
// isProduct 由 newPayOrderRow 用 productID != "" 传入，不另立参数：
// 两者必须同源，否则会出现「挂了商品却按充值校验」或反之的裂缝。
func validateOrderAmount(amount int, isProduct bool) error {
	if isProduct {
		return ValidateProductPrice(amount)
	}
	return ValidatePayAmount(amount)
}
