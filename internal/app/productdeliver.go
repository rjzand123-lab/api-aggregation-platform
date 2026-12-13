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
	// 邀请返利：钱已确认到账（本函数只在 PAID 后调用），与商品类型无关。
	// 放在发货前，保证「充值单」这种没有商品的订单也能返；
	// 幂等由 invite_rebates 的唯一索引兜住，重复回调不会重复返。
	a.RebateOnOrderPaid(order)
	product, missing := a.effectiveOrderProduct(order)
	if product == nil {
		// 两种「没有商品」：没挂商品 = 自定义金额充值（正常路径，保持原行为）；
		// 挂了但查不到 = 商品在付款后被删（异常，钱不能凭空消失）。
		if err := a.creditOrderToBalance(order); err != nil {
			a.deliverNeedManual(order, "充值入账失败："+err.Error()+"（需补发余额）")
			return
		}
		if missing {
			// 已按充值兜底，钱没丢；标记只为让人确认「这样处理对不对」，
			// 所以原因里必须写明已充余额，否则人工可能再补一份 → 双重补偿。
			a.deliverNeedManual(order, "商品已不存在（已按充值兜底，勿重复补发）")
		}
		return
	}
	switch product.Kind {
	case ProductKindTopup:
		// 只充余额，**不提等级**（2026-12-05 方案 A 定稿）。
		//
		// 需求原话：「每天送的用完了就自动停，即便充钱也不行，必须要把
		// 开关打开继续扣余额才行。」
		//
		// 所以充值不该自动解套：用户要解除「用完即停」，只能自己打开
		// 密钥上的「额度用尽后 → 继续扣余额」开关（grant_exhaust_action）。
		//
		// 顺带避免一个提权路径：提等级会让 resolveKeyCreatePerms 允许他
		// 新建一把能勾高档位的密钥，从而绕过「只有免费包 → 锁初级档」。
		if err := a.creditOrderToBalance(order); err != nil {
			// 余额没充上：标成需人工补发。绝不能标 DELIVERED——
			// 那会让「钱收了、余额没到」变成一件看不见的事。
			a.deliverNeedManual(order, "充值入账失败："+err.Error()+"（需补发余额）")
			return
		}
		a.markDeliver(order, DeliverStateDone)
	case ProductKindTier:
		// 档位月卡：发 user_tier_plans 一行，**不发额度包**。
		//
		// ## 为什么发月卡而不是直接提等级
		//
		// users.level 是标量、没有到期时间，写进去就是永久升级
		// （历史上 raiseUserLevel 用 `WHERE level < 1` 只升不降，该函数已删除）。于是用户买一次
		// 最便宜的档位包就永久变成付费用户，第二张月卡再也卖不出去——
		// 而「卖月卡」的全部意义就是**能反复卖**。
		//
		// 月卡自带 expire_at，过期后 TierPlanMask 返回 0，基准档位当场回落
		// （见 crosstier.go 的 ClientTierLevel）。不需要降级任务。
		// ## 2026-12-05 方案 A：也不提等级
		//
		// 月卡本身就是「档位授权」，由 TierPlanMask 实时生效（过期自动回落），
		// 不需要 users.level 参与。而提等级会顺带放宽建密钥时的档位上限
		// （resolveKeyCreatePerms），等于给了用户一条绕过「只有免费包锁初级」的路。
		if err := a.TierPlanAdd(order.UserID, product.TierMask,
			a.TierPlanExpireAt(product.ExpireDays), order.OutTradeNo,
			"购买商品#"+Itoa(product.ID)+"「"+product.Name+"」"); err != nil {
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
		// quota 包本身就是「可用包」，余额门 ② 会放行，无需提等级。
		a.markDeliver(order, DeliverStateDone)
	default:
		// kind 是发货分支的唯一依据，出现未知值说明数据被改脏。
		// 钱已经收了，先按充值兜底（至少钱不丢），再标记人工。
		if err := a.creditOrderToBalance(order); err != nil {
			a.deliverNeedManual(order, "未知商品类型 "+product.Kind+" 且充值兜底失败："+
				err.Error()+"（需人工核对）")
			return
		}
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
	// 分项额度原样抄进批次（2026-12-06）：三项全 0 的商品抄过去仍是全 0，
	// 批次被判成历史包、走单列口径，与改造前行为逐字一致。
	//
	// TokenLimit 不在这里自己算三项之和：usergrant/store_part2.go 的
	// mirrorLimit 已在写入口强制镜像，两处都算就会出现「谁覆盖谁」的
	// 不确定行为。商品表的 token_limit 由 ProductSave 镜像（见 product_parts.go）。
	if err := a.GrantAddBatch(&usergrant.Grant{
		UserID:         order.UserID,
		TierMask:       p.TierMask,
		TokenLimit:     p.TokenLimit,
		TokenLimitHit:  p.TokensHit,
		TokenLimitMiss: p.TokensMiss,
		TokenLimitOut:  p.TokensOut,
		// 商品表没有扣费模式列，取项目默认（半价），与管理员手工发放一致
		DeductMode: usergrant.DefaultDeductMode,
		Kind:       usergrant.GrantKindPaid,
		ExpireAt:   a.grantExpireAt(p.ExpireDays),
		Enabled:    true,
		// 备注写订单号：对账时要能从额度包反查到是哪一笔钱买的，
		// 只有商品名的话，「同一个商品买了两次」就分不清哪份是哪单。
		Remark: a.grantRemarkOf(order, p),
		// order_no 单独一列（2026-12-07）：备注是给人看的一句话，不能当查询条件。
		// 退款要按订单号**精确**找回这一份额度才能按它的已用比例折算可退金额；
		// 靠备注里搜字符串在有同名商品、多次购买时必然认错批次。
		OrderNo: order.OutTradeNo,
	}); err != nil {
		return err
	}
	return nil
}
