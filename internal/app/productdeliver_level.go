// 商品发货后的「用户等级」与「余额入账」（2026-12-05 从 productdeliver.go 拆出）。
//
// ## 为什么单独成文件
//
// productdeliver.go 加完 promoteToPaid 后越过 240 行死线。拆分依据是职责：
// 那边回答「发什么货」（按 kind 分支），本文件回答「发货之后用户状态怎么变」
// （等级、余额、备注格式）。后者与订单类型无关，三条分支都要用到。
//
// ## 等级提升是 2026-12-05 的甲方案核心
//
// 免费用户日额度用完后余额再多也拒绝（见 billing_part3.go 第 ② 道门），
// 所以买任何付费商品都必须把等级提到付费，否则就是「收钱不发货」。
package app

import "log"

// promoteToPaid 付费商品发货后把用户提为付费等级（**2026-12-05 新增调用**）
//
// ## 为什么现在必须调用它
//
// 2026-12-05 起免费用户的日额度（1000 万）用完后**余额再多也拒绝**
// （见 billing_part3.go 的第 ② 道门）。若买完东西不升级等级，会出现：
//
//	免费用户充 10 元 → 余额 10 元 → 日额度用完 → 依然 402
//	→ 他充的钱永远花不出去 = 收钱不发货
//
// 所以「买了任何付费商品」就等于「成为付费用户」：这是甲方案的核心，
// 也是「免费额度只是每天送的福利、付费才是出路」这条口径的落地点。
//
// ## 为什么不是「买月卡才升级」
//
// 三条发货分支（topup / quota / tier）都要调：额度包和充值同样解除
// 日额度锁死。只给月卡升级会让「买额度包的人用不了自己买的额度」。
//
// ## 失败不阻断发货
//
// 等级提升失败只打日志：货已经发出去了，把它当失败会把订单标成
// PARTIAL 并触发人工补发，而人工也补不了「等级」这件事（补错就是双重发货）。
// 用户实际损失也小：等级没提上，但他的额度包已入库，管理员可手工补等级。
func (a *App) promoteToPaid(order *PayOrder, p *Product) {
	tierMask := 0
	if p != nil {
		tierMask = p.TierMask
	}
	if err := a.raiseUserLevel(order.UserID, tierMask); err != nil {
		log.Printf("pay: 等级提升失败 user_id=%d out_trade_no=%s: %v", order.UserID, order.OutTradeNo, err)
	}
}

// raiseUserLevel 把用户提到「付费」等级（只升不降）
//
// ## 2026-12-05 关键修正：**不再因 tier_mask=0 而跳过**
//
// 旧实现在 tierMask==0 时直接 return，理由是「商品配错了，掩码为空」。
// 但**充值商品的 tier_mask 恒为 0**（topup 不挂档位，见 products 表：
// 余额 10/50/100/500 元的 tier_mask 全是 0）。于是：
//
//	免费用户充值 10 元 → tier_mask=0 → 跳过升级 → 仍 level=0
//	→ 日额度用完 → 余额门 ② 拒绝 → **他充的钱永远花不出去**
//
// 这正是「收钱不发货」。本函数现在只回答一个问题：**这个人付过钱了吗**。
// 只要付过钱（不论买的是什么），他就是付费用户。
//
// 参数 tierMask 因此变为「仅用于日志」，语义上不再参与判定。
//
// ## 2026-12-04 简化：等级不再看档位
//
// 旧实现用 MaskMaxTier(tierMask) 从掩码取最高档作为新等级——那是四级
// 体系的逻辑（买高级包 → level=2，买最高档包 → level=3）。两级体系下
// 等级只有 0/1，任何付费商品的效果都是「把他变成付费用户」，
// 包内档位差异体现在额度包的 tier_mask 与额度上，与等级无关。
//
// ## WHERE level < ? 是「只升不降」的唯一实现点
//
// 已是付费用户的买第二个档位包，条件不成立 → 影响 0 行 → 等级不动。
// 这**不算失败**（他本来就是付费用户），所以不检查影响行数。
// 也不先读出来再判断：读与写之间管理员可能改过等级，判断通过后写进去
// 就把管理员的操作覆盖了，带条件的 UPDATE 交给行锁处理。
func (a *App) raiseUserLevel(userID, tierMask int) error {
	if userID <= 0 {
		return nil
	}
	_, _, err := a.DB.Exec(
		"UPDATE users SET level = ? WHERE id = ? AND level < ?", LevelPaid, userID, LevelPaid)
	if err == nil {
		log.Printf("pay: 用户升级为付费 user_id=%d tier_mask=%d", userID, tierMask)
	}
	return err
}

// grantExpireAt 有效期天数 → 到期时间串
//
// 0（或负数）= 永不过期，返回空串：Grant.ExpireAt 的约定是「空 = 永不过期」，
// 落库时 AddBatch 会把空串写成 NULL（见 usergrant/store_part2.go）。
// 格式必须与 Grant.ExpireAt 的注释一致（站内时区 YYYY-MM-DD HH:MM:SS），
// 用 a.Now() 而不是 time.Now()：服务器时区与站点时区不一致时，
// 到期日会整体偏移一天，用户看到的「30 天」实际只有 29 天。
func (a *App) grantExpireAt(days int) string {
	if days <= 0 {
		return ""
	}
	return a.Now().AddDate(0, 0, days).Format("2006-01-02 15:04:05")
}

// grantRemarkOf 额度包备注（含订单号，便于对账）
func (a *App) grantRemarkOf(order *PayOrder, p *Product) string {
	return truncRunes("订单 "+order.OutTradeNo+" 购买商品#"+itoa(p.ID)+"「"+p.Name+"」", 200)
}

// creditOrderToBalance 把订单金额全额充进余额（分 → 元）
//
// PayCreditBalance 内部走 billingApply 写流水与资金审计账本、并正确处理
// 赠送批次结算——不自己拼 UPDATE users 就是为了不绕过这些。用它而不是
// BalanceAdjust：后者把流水写成 adjust（管理员调整），充值混进调整统计
// 会让对账时分不清「哪些是人工动的」。
func (a *App) creditOrderToBalance(order *PayOrder) {
	a.PayCreditBalance(order.UserID, float64(order.Amount)/100,
		"在线支付充值 "+order.OutTradeNo)
}
