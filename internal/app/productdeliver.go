// 商品订单的发货：钱到账之后，按商品类型决定用户**真正拿到了什么**。
//
// 为什么单独一个文件而不塞进 paynotify.go：那个文件讲的是「怎么确认钱到账」，
// 本文件讲的是「到账之后给什么」。两者失败面完全不同——前者怕伪造回调，
// 后者怕「钱收了、货没发」。混在一起时，改发货规则要在验签/查单/幂等的
// 代码之间来回找，很容易顺手把幂等那一段改坏。
//
// 三条硬约束（都在本文件内收口）：
//
//  1. **只有一条入账路径**。deliverPaidOrder 只允许在 paynotify.go 的
//     settlePaidOrder 里、且必须在那条带 status='CREATED' 条件的 UPDATE
//     影响 1 行**之后**调用。防重复发货靠的就是那条 UPDATE 的行锁，
//     本文件刻意不重复做幂等判断——重复判断只会让人误以为「这里能单独调」。
//  2. **发货失败不返回错误**。钱已经收到了，此时返回错误会让平台重试回调，
//     而重试会因为订单已是 PAID 被跳过，于是**永远发不出去**。失败一律
//     「醒目日志 + 写 deliver_state」（FAILED / PARTIAL，见下方常量）。
//  3. **等级只升不降**：提等级用 WHERE level < ?，已最高档的用户不会被降级。
package app

import (
	"log"
	"strings"

	"aiapigo/internal/app/usergrant"
)

// 订单发货状态（pay_orders.deliver_state 的取值）
//
// 空串 = 无需发货（自定义金额充值）或还没走到发货。刻意不给「处理中」这种
// 中间态：发货是同步做完的，多一个中间态只会让「卡在中间」的单子无人认领。
const (
	// DeliverStateDone 已发货（额度包已入账 / 余额已充上）
	DeliverStateDone = "DELIVERED"
	// DeliverStateFailed 什么都没发出去，钱已收，需人工**完整补发**
	DeliverStateFailed = "FAILED"
	// DeliverStatePartial 额度包已发出、等级没提上，需人工**只补等级**
	//
	// 必须与 FAILED 分开：人工看到 FAILED 会补一整份额度包，而这里包其实
	// 已经在库里了，再补一份就是双重发货（用户白拿两份额度）。
	DeliverStatePartial = "PARTIAL"
)

// deliverPaidOrder 按商品类型发货
//
// 调用前提见文件头第 1 条。本函数**永远不返回错误**：它的返回值对调用方
// 没有意义（调用方不能让回调方重试），失败信息只走日志与订单标记。
func (a *App) deliverPaidOrder(order *PayOrder) {
	if a == nil || a.DB == nil || order == nil || order.UserID <= 0 {
		return
	}
	product, missing := a.orderProduct(order)
	if product == nil {
		// 两种「没有商品」：没挂商品 = 自定义金额充值（正常路径，保持原行为）；
		// 挂了但查不到 = 商品在付款后被删（异常，钱不能凭空消失）。
		a.creditOrderToBalance(order)
		if missing {
			// 已按充值兜底，钱没丢；标记只为让人确认「这样处理对不对」，
			// 所以原因里必须写明已充余额，否则人工可能再补一份 → 双重补偿。
			a.deliverNeedManual(order, "商品已不存在（已按充值兜底，勿重复补发）")
		}
		return
	}
	switch product.Kind {
	case ProductKindTopup:
		a.creditOrderToBalance(order)
		a.markDeliver(order, DeliverStateDone)
	case ProductKindTier:
		// 档位月卡（2026-12-05 改造）：发 user_tier_plans 一行，**不发额度包**、
		// **不改 users.level**。
		//
		// ## 为什么不再提等级
		//
		// users.level 是标量、没有到期时间，写进去就是永久升级
		// （raiseUserLevel 用 `WHERE level < 1` 只升不降）。于是用户买一次
		// 最便宜的档位包就永久变成付费用户，第二张月卡再也卖不出去——
		// 而「卖月卡」的全部意义就是**能反复卖**。
		//
		// 月卡自带 expire_at，过期后 TierPlanMask 返回 0，基准档位当场回落
		// （见 crosstier.go 的 ClientTierLevel）。不需要降级任务。
		if err := a.TierPlanAdd(order.UserID, product.TierMask,
			a.TierPlanExpireAt(product.ExpireDays), order.OutTradeNo,
			"购买商品#"+itoa(product.ID)+"「"+product.Name+"」"); err != nil {
			a.deliverNeedManual(order, "档位月卡发放失败："+err.Error()+"（需补发月卡）")
			return
		}
		a.markDeliver(order, DeliverStateDone)
	case ProductKindQuota:
		if err := a.addGrantPack(order, product); err != nil {
			// 什么都没发出去，人工可以安全地补一整份
			a.deliverNeedManual(order, "额度包发放失败："+err.Error()+"（需补发额度包）")
			return
		}
		a.markDeliver(order, DeliverStateDone)
	default:
		// kind 是发货分支的唯一依据，出现未知值说明数据被改脏。
		// 钱已经收了，先按充值兜底（至少钱不丢），再标记人工。
		a.creditOrderToBalance(order)
		a.deliverNeedManual(order, "未知商品类型 "+product.Kind+"（已按充值兜底，勿重复补发）")
	}
}

// orderProduct 解析订单挂的商品
//
// missing 用来区分「没挂商品」（自定义金额充值，正常）与「挂了但查不到」
// （商品被删，异常，要标记人工）——两者处理不同，不能都当正常。
func (a *App) orderProduct(order *PayOrder) (product *Product, missing bool) {
	pid := atoiSafe(strings.TrimSpace(order.ProductID))
	if pid <= 0 {
		return nil, false
	}
	p, err := a.ProductByID(pid)
	if err != nil || p == nil {
		return nil, true
	}
	return p, false
}

// addGrantPack 给用户加一份**付费**额度包（tier / quota 共用）
//
// kind 必须是 usergrant.GrantKindPaid：赠送包不提升限速档位（见
// usergrant/grantset_tier.go 文件头），用户付了钱却按原等级被限速，
// 等于「买了高级月卡但速度还是初级」——这正是付费包要区分 kind 的原因。
//
// 发包与提等级刻意分两步（本函数只管发包）：发包失败 = 什么都没发，
// 提等级失败 = 包已经发出去了。两种失败的补救动作不同，混在一个 error 里
// 会让调用方分不清该补一整份还是只补等级（补错就是双重发货）。
func (a *App) addGrantPack(order *PayOrder, p *Product) error {
	if err := a.GrantAddBatch(&usergrant.Grant{
		UserID:     order.UserID,
		TierMask:   p.TierMask,
		TokenLimit: p.TokenLimit,
		// 商品表没有扣费模式列，取项目默认（半价），与管理员手工发放一致
		DeductMode: usergrant.DefaultDeductMode,
		Kind:       usergrant.GrantKindPaid,
		ExpireAt:   a.grantExpireAt(p.ExpireDays),
		Enabled:    true,
		// 备注写订单号：对账时要能从额度包反查到是哪一笔钱买的，
		// 只有商品名的话，「同一个商品买了两次」就分不清哪份是哪单。
		Remark: a.grantRemarkOf(order, p),
	}); err != nil {
		return err
	}
	return nil
}

// raiseUserLevel 把用户提到「付费」等级（只升不降）
//
// ## 2026-12-04 简化：不再看 tier_mask
//
// 旧实现用 `MaskMaxTier(tierMask)` 从掩码里取最高档作为新等级——那是
// 四级体系的逻辑（买高级包 → level=2，买最高档包 → level=3）。
//
// 两级体系下等级只有 0/1，任何档位包的效果都是「把他变成付费用户」，
// 包内档位差异体现在额度包的 tier_mask 与额度上，与等级无关。
// 所以现在直接提到 LevelPaid，不再解析掩码。
//
// ## 为什么仍然保留 tierMask 参数
//
// 调用点要打印日志（哪个商品配了哪个掩码），且将来若重新引入多级，
// 签名不用改。当前实现刻意不使用它——用 `_ = tierMask` 明示这一点，
// 而不是删掉参数让调用点跟着改。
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
	// 掩码为 0 说明商品配错了（没有任何档位位）。不报错：
	// 额度包已经发出去了，这里再报失败会把整单标成需人工，而人工也无从补起。
	if tierMask == 0 {
		log.Printf("pay: 商品档位掩码为空（tier_mask=0），跳过等级提升 user_id=%d", userID)
		return nil
	}
	_, _, err := a.DB.Exec(
		"UPDATE users SET level = ? WHERE id = ? AND level < ?", LevelPaid, userID, LevelPaid)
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
