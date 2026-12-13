// 邀请机制的返利与赠包（2026-12-13）：注册赠包、付费返利、退款扣回。
//
// 口径：免邀请码注册；每邀 1 人送 1 个初级额度包；被邀请人每笔到账订单
// 返邀请人实付 5% 进**充值余额**；只返一级；每人最多 3 笔；退款扣回。
//
// 返利写 balance 不写 granted_balance：后者是赠送额（会过期、不能买包），
// 而需求要的是「能当钱用」的返利。
//
// 幂等三处全是「唯一约束/条件更新影响行数」判定，不先查后写（并发下必漏）：
// invite_rebates.uk_order 防同单重复返，invite_grants.uk_invitee 防重复赠包，
// status granted→revoked 防重复扣回。
package app

import (
	"log"
	"strings"

	"aiapigo/internal/app/usergrant"
)

// 邀请机制的默认配置（可被 settings 覆盖）
const (
	// inviteDefaultRatePercent 返利比例（整数百分比）
	inviteDefaultRatePercent = 5
	// inviteDefaultMaxRebates 每个被邀请人最多触发几笔返利
	inviteDefaultMaxRebates = 3
	// 邀请码字符集：去掉易混的 0/O/1/I/l，避免用户手抄出错
	inviteCodeAlphabet = "23456789abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ"
	// inviteCodeLen 邀请码长度：32^12 空间，不可枚举
	inviteCodeLen = 12
)

// inviteSetting 读邀请相关配置
//
// 不复用 SettingGet：它在进程内缓存未初始化时（单测的最小 App）**直接返回
// 默认值而不查库**，表现为「后台改了配置、这里永远读到旧值」。
// 邀请配置是低频读取（注册/返利时才读），直接查库更可靠。
func (a *App) inviteSetting(key, def string) string {
	if a == nil || a.DB == nil {
		return def
	}
	row, err := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey = ? LIMIT 1", key)
	if err != nil || row == nil {
		return def
	}
	v := strOf(row, "svalue")
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// inviteRatePercent 当前返利比例（settings.invite_rebate_percent，越界回落默认）
func (a *App) inviteRatePercent() int {
	n := atoiSafe(a.inviteSetting("invite_rebate_percent", ""))
	if n <= 0 || n > 100 {
		return inviteDefaultRatePercent
	}
	return n
}

// inviteMaxRebates 当前每人返利上限（settings.invite_rebate_max）
func (a *App) inviteMaxRebates() int {
	n := atoiSafe(a.inviteSetting("invite_rebate_max", ""))
	if n <= 0 || n > 100 {
		return inviteDefaultMaxRebates
	}
	return n
}

// InviteRatePercentPublic 返利比例（给前端展示规则用）
func (a *App) InviteRatePercentPublic() int { return a.inviteRatePercent() }

// InviteMaxRebatesPublic 每人返利上限（给前端展示规则用）
func (a *App) InviteMaxRebatesPublic() int { return a.inviteMaxRebates() }

// InviteCodeOf 取用户邀请码；没有就生成一个并落库（幂等，并发由唯一索引兜住）
//
// 为什么按需生成而不是注册时一次性写好：存量用户没有邀请码，若在注册时
// 才生成，老用户永远拿不到自己的分享链接。按需生成对存量与新用户是同一条路径。
func (a *App) InviteCodeOf(userID int) string {
	if a == nil || a.DB == nil || userID <= 0 {
		return ""
	}
	var code string
	if row, _ := a.DB.QueryRow("SELECT invite_code FROM users WHERE id = ?", userID); row != nil {
		code = strOf(row, "invite_code")
	}
	if code != "" {
		return code
	}
	// 生成后带条件更新：只有当前为空才写，避免并发覆盖成两个不同码
	for i := 0; i < 5; i++ {
		cand := inviteRandomCode()
		if cand == "" {
			return ""
		}
		aff, _, err := a.DB.Exec(
			"UPDATE users SET invite_code = ? WHERE id = ? AND (invite_code IS NULL OR invite_code = '')",
			cand, userID)
		if err != nil {
			log.Printf("invite: 生成邀请码失败 user=%d: %v", userID, err)
			return ""
		}
		if aff > 0 {
			return cand
		}
		// 没写进去：要么并发已经有人写了（读出来用他的），要么撞了唯一索引
		if row, _ := a.DB.QueryRow("SELECT invite_code FROM users WHERE id = ?", userID); row != nil {
			if got := strOf(row, "invite_code"); got != "" {
				return got
			}
		}
	}
	return ""
}

// InviterIDByCode 按邀请码反查邀请人 id；无效/不存在一律回 0（注册流程静默忽略）
func (a *App) InviterIDByCode(code string) int {
	code = strings.TrimSpace(code)
	// 邀请码只可能是固定字符集与长度：格式不符直接回 0，不查库
	if len(code) != inviteCodeLen {
		return 0
	}
	for _, c := range code {
		if !strings.ContainsRune(inviteCodeAlphabet, c) {
			return 0
		}
	}
	if a == nil || a.DB == nil {
		return 0
	}
	row, _ := a.DB.QueryRow("SELECT id, enabled FROM users WHERE invite_code = ? LIMIT 1", code)
	if row == nil {
		return 0
	}
	// 被禁用账号的邀请码同样失效：否则封了号还能继续拉人
	if intOf(row, "enabled") != 1 {
		return 0
	}
	return intOf(row, "id")
}

// GrantInviteSignupBonus 给邀请人发 1 个初级额度包
//
// 幂等：invite_grants 的 uk_invitee 先占位再发包，占位失败即「已经发过」。
// 返回是否真的发了（false = 已发过或参数无效）。
func (a *App) GrantInviteSignupBonus(inviterID, inviteeID int) bool {
	if a == nil || a.DB == nil || inviterID <= 0 || inviteeID <= 0 || inviterID == inviteeID {
		return false
	}
	// 先占位：唯一索引保证「同一被邀请人只发一次」
	aff, _, err := a.DB.Exec(
		"INSERT IGNORE INTO invite_grants (inviter_id, invitee_id) VALUES (?,?)", inviterID, inviteeID)
	if err != nil {
		log.Printf("invite: 占位赠包记录失败 inviter=%d invitee=%d: %v", inviterID, inviteeID, err)
		return false
	}
	if aff == 0 {
		return false
	}
	product := a.inviteBonusProduct()
	if product == nil {
		log.Printf("invite: 找不到初级额度包商品，邀请赠包跳过 inviter=%d invitee=%d", inviterID, inviteeID)
		return false
	}
	g := &usergrant.Grant{
		UserID:         inviterID,
		TierMask:       product.TierMask,
		TokenLimit:     product.TokenLimit,
		TokenLimitHit:  product.TokensHit,
		TokenLimitMiss: product.TokensMiss,
		TokenLimitOut:  product.TokensOut,
		DeductMode:     usergrant.DefaultDeductMode,
		// 赠送包：不提升限速档位（见 usergrant/grantset_tier.go 文件头）
		Kind:     usergrant.GrantKindGift,
		ExpireAt: a.grantExpireAt(product.ExpireDays),
		Enabled:  true,
		Remark:   "邀请注册赠送（被邀请人 #" + Itoa(inviteeID) + "）",
	}
	if err := a.GrantAddBatch(g); err != nil {
		// 发包失败要把占位记录删掉，否则这个人永远补不了包
		a.DB.Exec("DELETE FROM invite_grants WHERE invitee_id = ?", inviteeID)
		log.Printf("invite: 邀请赠包发放失败 inviter=%d invitee=%d: %v", inviterID, inviteeID, err)
		return false
	}
	if g.ID > 0 {
		a.DB.Exec("UPDATE invite_grants SET batch_id = ? WHERE invitee_id = ?", g.ID, inviteeID)
	}
	log.Printf("invite: 已向邀请人 %d 发放注册赠包（被邀请人 %d，商品 %s）", inviterID, inviteeID, product.Name)
	return true
}

// inviteBonusProduct 取「初级额度包」商品
//
// 只认 settings.invite_grant_product 指定的商品 id，**不做价格回落**。
//
// 为什么去掉「最便宜额度包」的兜底：那会让赠包数量取决于当时库里有什么
// 商品——管理员加了一个 1 元的促销包，所有新邀请的赠品当场变成 1 元包，
// 而需求写死的是「初级额度包」。宁可没配就不发（日志会喊），也不发错东西。
//
// 也不硬编码 token 数量：包的量会随迁移重算（见 migrate_planbase_v3/v4），
// 硬编码必然漂移。
func (a *App) inviteBonusProduct() *Product {
	id := atoiSafe(a.inviteSetting("invite_grant_product", ""))
	if id <= 0 {
		return nil
	}
	p, err := a.ProductByID(id)
	if err != nil || p == nil {
		return nil
	}
	// 只接受额度包：配成充值/月卡会让「赠包」变成送钱或送档位
	if p.Kind != ProductKindQuota {
		return nil
	}
	return p
}

// RebateOnOrderPaid 订单确认到账后给邀请人返利
//
// 调用点：所有把订单写成 PAID 的路径（在线回调、查单补入、余额支付当场）。
// 幂等：uk_order 唯一索引，重复调用只会命中已有行。
func (a *App) RebateOnOrderPaid(order *PayOrder) {
	if a == nil || a.DB == nil || order == nil || order.ID <= 0 || order.UserID <= 0 {
		return
	}
	inviterID := a.inviterOf(order.UserID)
	if inviterID <= 0 || inviterID == order.UserID {
		return
	}
	// 实付金额：PayAmount 是平台回报的实付（含附加费），0 表示平台没回，按 Amount
	amountFen := order.PayAmount
	if amountFen <= 0 {
		amountFen = order.Amount
	}
	if amountFen <= 0 {
		return
	}
	// 上限：该邀请人从这个被邀请人身上已经拿过几笔（含已撤销的，撤销也占名额）
	max := a.inviteMaxRebates()
	var used int
	if row, _ := a.DB.QueryRow(
		"SELECT COUNT(*) AS n FROM invite_rebates WHERE inviter_id = ? AND invitee_id = ?",
		inviterID, order.UserID); row != nil {
		used = intOf(row, "n")
	}
	if used >= max {
		return
	}
	rate := a.inviteRatePercent()
	amount := roundTo(float64(amountFen)/100*float64(rate)/100, 6)
	if amount <= 0 {
		return
	}
	// 占位（唯一索引兜住同一订单重复入账）；金额与比例同时落库，作为发放快照
	aff, _, err := a.DB.Exec(
		"INSERT IGNORE INTO invite_rebates "+
			"(inviter_id, invitee_id, order_id, out_trade_no, order_amount, rate_percent, amount, status) "+
			"VALUES (?,?,?,?,?,?,?,?)",
		inviterID, order.UserID, order.ID, order.OutTradeNo,
		roundTo(float64(amountFen)/100, 6), rate, amount, "granted")
	if err != nil {
		log.Printf("invite: 返利占位失败 order=%s: %v", order.OutTradeNo, err)
		return
	}
	if aff == 0 {
		return
	}
	// 入账到充值余额：creditBalance 只加 balance 与 granted_balance，
	// 这里 grantDelta 传 0，即只进充值余额
	if err := a.creditBalance(inviterID, amount, 0); err != nil {
		// 钱没加上：把占位删掉，让后续重试还能补（唯一索引不能留假记录）
		a.DB.Exec("DELETE FROM invite_rebates WHERE order_id = ? AND status = 'granted'", order.ID)
		log.Printf("invite: 返利入账失败 inviter=%d order=%s: %v", inviterID, order.OutTradeNo, err)
		return
	}
	a.logInviteBalance(inviterID, "invite_rebate", amount,
		"邀请返利：被邀请人 #"+Itoa(order.UserID)+" 订单 "+order.OutTradeNo+
			" 实付 "+FmtMoney(float64(amountFen)/100, 2)+" 元 × "+Itoa(rate)+"%")
	log.Printf("invite: 已返利 inviter=%d invitee=%d order=%s 金额=%.6f",
		inviterID, order.UserID, order.OutTradeNo, amount)
}

// RevokeRebateOnRefundByNo 按订单号扣回返利（退款链路手上只有订单号）
func (a *App) RevokeRebateOnRefundByNo(outTradeNo string) {
	if a == nil || a.DB == nil || strings.TrimSpace(outTradeNo) == "" {
		return
	}
	row, _ := a.DB.QueryRow("SELECT order_id FROM invite_rebates WHERE out_trade_no = ? LIMIT 1", outTradeNo)
	if row == nil {
		return
	}
	a.RevokeRebateOnRefund(int64(intOf(row, "order_id")), outTradeNo)
}

// RevokeRebateOnRefund 订单退款时扣回已发返利
//
// 幂等：status 由 granted → revoked 的条件更新，影响 0 行即「已经撤过」。
// 允许把邀请人余额扣成负数：返利是白给的，退款时必须能收回来，
// 否则「自己开小号刷返利再退款」就是纯赚。
func (a *App) RevokeRebateOnRefund(orderID int64, outTradeNo string) {
	if a == nil || a.DB == nil || orderID <= 0 {
		return
	}
	var inviterID, inviteeID int
	var amount float64
	row, _ := a.DB.QueryRow(
		"SELECT inviter_id, invitee_id, amount FROM invite_rebates "+
			"WHERE order_id = ? AND status = 'granted' LIMIT 1", orderID)
	if row == nil {
		return
	}
	inviterID = intOf(row, "inviter_id")
	inviteeID = intOf(row, "invitee_id")
	amount = floatOf(row, "amount")
	if inviterID <= 0 || amount <= 0 {
		return
	}
	aff, _, err := a.DB.Exec(
		"UPDATE invite_rebates SET status = 'revoked', revoked_at = NOW() "+
			"WHERE order_id = ? AND status = 'granted'", orderID)
	if err != nil {
		log.Printf("invite: 撤销返利失败 order=%s: %v", outTradeNo, err)
		return
	}
	if aff == 0 {
		return
	}
	// 扣回：不走 debitBalance 的余额下限判断（那会拒绝把余额扣成负数），
	// 直接一条带符号的 UPDATE，语义是「这笔返利本来就不该给」。
	if _, _, err := a.DB.Exec(
		"UPDATE users SET balance = balance - ? WHERE id = ?", amount, inviterID); err != nil {
		// 扣不回来只能告警：订单已退款，账务上必须留痕让人工核对
		log.Printf("invite: 退款扣回返利失败 inviter=%d order=%s amount=%.6f: %v",
			inviterID, outTradeNo, amount, err)
		return
	}
	a.logInviteBalance(inviterID, "invite_revoke", -amount,
		"邀请返利扣回：被邀请人 #"+Itoa(inviteeID)+" 订单 "+outTradeNo+" 退款")
	log.Printf("invite: 已扣回返利 inviter=%d invitee=%d order=%s 金额=%.6f",
		inviterID, inviteeID, outTradeNo, amount)
}

// inviterOf 取某用户的邀请人 id（无则 0）
func (a *App) inviterOf(userID int) int {
	if a == nil || a.DB == nil || userID <= 0 {
		return 0
	}
	row, _ := a.DB.QueryRow("SELECT inviter_id FROM users WHERE id = ?", userID)
	if row == nil {
		return 0
	}
	return intOf(row, "inviter_id")
}

// inviteRandomCode 生成一个邀请码（crypto/rand，不可预测）
//
// 熵源失败时返回空串由调用方放弃本次生成：邀请码是可预测就会被人猜码
// 冒领赠包，宁可这次不生成也不退回 math/rand 或时间戳。
func inviteRandomCode() string {
	b := make([]byte, inviteCodeLen)
	if _, err := randRead(b); err != nil {
		log.Printf("invite: 生成邀请码熵源失败: %v", err)
		return ""
	}
	out := make([]byte, inviteCodeLen)
	n := byte(len(inviteCodeAlphabet))
	for i := range b {
		out[i] = inviteCodeAlphabet[int(b[i])%int(n)]
	}
	return string(out)
}

// logInviteBalance 记一条余额流水（balance_after 必须读回真实值）
func (a *App) logInviteBalance(userID int, typ string, delta float64, remark string) {
	var after float64
	if row, _ := a.DB.QueryRow("SELECT balance FROM users WHERE id = ?", userID); row != nil {
		after = floatOf(row, "balance")
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO balance_logs (user_id, type, amount, balance_after, grant_part, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?)",
		userID, typ, roundTo(delta, 6), roundTo(after, 6), 0, TruncRunes(remark, 200), "system")
	if err != nil {
		log.Printf("invite: 写余额流水失败 user=%d type=%s: %v", userID, typ, err)
	}
}
