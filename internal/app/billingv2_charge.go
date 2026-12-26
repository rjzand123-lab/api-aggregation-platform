// 阶段 6 请求计费新路径（billing_v2=1）：价格快照 → 预扣 → 结算。
// 旧路径（billing_v2=0，保留用于回滚）直接 billingApply 扣 users.balance；新路径保留同一套计价口径但落到账本：
// PreHold(reqID, account, 预估额) 冻结到 holds，Settle(reqID, 实际额) 冻结转实扣、多退少补、写 settle 分录。
// 请求级 request_id 用 request_logs.id 派生 `log:<id>`（无 logID 时退回旧路径，不制造无法对账的账）。
// 结算后回写 request_logs 账单列（computed_cost_u/charged_u/billing_status/hold_id/settle_at/idempotency_key）；新列缺失时降级只写旧 cost。
package app

import (
	"errors"
	"log"
	"strings"

	"aiapigo/internal/app/billingv2"
)

// billingChargeV2 新账本计费入口（BillingCharge 在 billing_v2=1 时调用）。
//
// 返回实收金额（元，旧签名口径）。保持旧语义：零价/免费模型也要记录消耗
// （免费模型写 0 元预扣/结算并保留快照）；Token Plan 通道仍走旧额度包。
func (a *App) billingChargeV2(c *Client, userID, sourceID, sourceKeyID int, model, fallbackModel string,
	tokens Usage, requestLogID int64, stream bool) float64 {
	if requestLogID <= 0 || a.BillingV2Store() == nil {
		return a.billingChargeLegacy(c, userID, sourceID, sourceKeyID, model, fallbackModel, tokens, requestLogID, stream)
	}
	// 阶段 6：价格快照走 billingv2.Resolve（冻结版本/规则/系数/分项金额）。
	// Resolve 失败（版本种子未跑/无匹配规则等）回退旧公式与旧价格表，
	// 并仍落一份 snapshot（cost 由旧公式反填）便于对账；旧公式是唯一
	// 兼容兜底，不能因价格域未种子化让计费停摆。
	usedExtra := a.UsedExtraTier(c, sourceID)
	freeModel := a.IsFreeModelAny(model, fallbackModel)
	ownKey := a.IsOwnContributedKey(userID, sourceKeyID)
	ownerID := 0
	if src := a.SourceByID(sourceID); src != nil {
		ownerID = SourceOwnerID(src)
	}
	ownAccount := ownKey || (ownerID > 0 && ownerID == userID)
	var (
		cost       float64
		charged    float64
		snapshotID int64
		resolveOK  bool
	)
	snap, serr := a.resolvePriceSnapshot(c, userID, sourceID, model, tokens, freeModel, ownAccount, requestLogID)
	if serr == nil && snap != nil {
		resolveOK = true
		snapshotID = snap.Snapshot.ID
		if view, verr := billingv2.SnapshotView(snap.Snapshot); verr == nil && view != nil && view.Cost != nil {
			cost = microYuanFloat(view.Cost.Subtotal)
			charged = microYuanFloat(view.Cost.Final)
		}
	}
	if !resolveOK {
		price := a.BillingPrice(sourceID, model)
		if price == nil && fallbackModel != "" && fallbackModel != model {
			price = a.BillingPrice(sourceID, fallbackModel)
		}
		cost = BillingCost(price, BillingTokens{
			Prompt: tokens.Prompt, Completion: tokens.Completion, Cached: tokens.Cached,
		})
		factor := a.GrantPriceFactor(c, usedExtra) * a.paygTierFactorFor(sourceID)
		if ownAccount {
			factor = PlatformFeeFactor
		}
		charged = roundTo(cost*factor, 6)
		if freeModel {
			charged = 0
		}
	}
	if freeModel {
		charged = 0
	}
	a.writeRequestLogCost(requestLogID, cost)

	// 零价 / 免费模型：仍写一条 0 元预扣+结算（保留消耗记录），不扣余额。
	if cost <= 0 || charged <= 0 {
		a.billingV2ZeroCharge("log:"+Itoa(int(requestLogID)), userID, requestLogID, snapshotID)
		if !freeModel {
			a.consumeTokenPlan(c, userID, tokens, sourceID, 0, model, 0, stream)
		}
		return 0
	}

	// Token Plan 通道：保留旧额度包扣减（套餐域切换见 task 6.10/6.12）。
	tier := keyTierOf(c)
	if src := a.SourceByID(sourceID); src != nil {
		if t := TierEffective(intOf(src, "tier")); t >= 0 && t <= TierMax {
			tier = t
		}
	}
	if a.pickBillingChannelForTier(c, tier) == ChannelTokenPlan {
		a.consumeTokenPlan(c, userID, tokens, sourceID, charged, model, requestLogID, stream)
		a.accumKeyQuotaUsed(c, charged)
		a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
		return charged
	}

	reqID := "log:" + Itoa(int(requestLogID))
	st := a.BillingV2Store()
	acc, err := a.ensureBillingUserAccount(userID)
	if err != nil {
		log.Printf("[billingv2] 用户账户准备失败 user=%d req=%s: %v", userID, reqID, err)
		a.billingV2MarkLogFailed(requestLogID, reqID)
		return 0
	}
	chargedU, err := yuanMicro(charged)
	if err != nil || chargedU <= 0 {
		a.billingV2MarkLogFailed(requestLogID, reqID)
		return 0
	}
	if !ownAccount {
		chargedU = a.pluginQuote(requestLogID, chargedU, tokens)
		charged = microYuanFloat(chargedU)
	}
	policy := billingv2.PolicyFromEnforce(a.BillingEnforced())

	// 预扣：按应收额冻结（BillingCharge 在响应结束后才调用，实际额已知，
	// 预扣=实际）。余额不足时：
	//   - enforce 开启 → 拒绝，billing_status=failed（与旧 BillingGate 拒绝一致）；
	//   - enforce 关闭 → 冻结可用部分（可为 0），结算按允许负余额处理（仅流式
	//     有透支口径：非流式最低 0，结算差额超可用时按策略拒绝）。
	preU := chargedU
	if acc.AvailableU < preU {
		if policy.Enforce {
			log.Printf("[billingv2] 预扣余额不足 user=%d req=%s need=%d avail=%d", userID, reqID, preU, acc.AvailableU)
			a.billingV2MarkLogFailed(requestLogID, reqID)
			return 0
		}
		preU = acc.AvailableU
		if preU < 0 {
			preU = 0
		}
	}
	if _, err := st.PreHold(reqID, acc.ID, preU); err != nil && !errors.Is(err, billingv2.ErrDuplicateKey) {
		log.Printf("[billingv2] 预扣失败 user=%d req=%s amount=%d: %v", userID, reqID, preU, err)
		a.billingV2MarkLogFailed(requestLogID, reqID)
		return 0
	}

	// 结算：实际额 = chargedU。非流式请求不允许把余额扣成负数（旧 debitBalance
	// 下限 0：可用不够时易扣不足，仍记流水）；流式保留透支（结算策略放行）。
	settlePolicy := policy
	if stream && !a.BillingEnforced() && preU < chargedU {
		// 补扣差额走允许负余额（与旧 -MaxNegativeBalanceYuan 的透支语义一致）
		settlePolicy = billingv2.SettlePolicy{Enforce: false}
	}
	res, serr := st.Settle(reqID, chargedU, billingv2.SettleDetail{
		RequestLogID: requestLogID,
		Note:         "model " + model,
	}, settlePolicy)
	if serr != nil {
		if !stream && preU < chargedU && !policy.Enforce {
			// 非流式、enforce 关：按可用额封顶结算（不扣成负数），多出部分收不到
			if avail, gerr := st.GetAccount(acc.ID); gerr == nil {
				capU := avail.AvailableU + preU
				if capU < 0 {
					capU = 0
				}
				res, serr = st.Settle(reqID, capU, billingv2.SettleDetail{
					RequestLogID: requestLogID,
					Note:         "model " + model + "（余额不足，按可用封顶）",
				}, billingv2.SettlePolicy{Enforce: false})
			}
		}
		if serr != nil {
			log.Printf("[billingv2] 结算失败 user=%d req=%s actual=%d: %v", userID, reqID, chargedU, serr)
			a.billingV2MarkLogFailed(requestLogID, reqID)
			return 0
		}
	}
	if acc2, gerr := st.GetAccount(acc.ID); gerr == nil {
		a.syncUserBalanceFromLedger(userID, acc2)
	}
	a.writeRequestLogBillingV2(requestLogID, reqID, snapshotID, chargedU)
	_ = res
	a.accumKeyQuotaUsed(c, charged)
	if ownAccount {
		a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
	}
	return charged
}

// billingV2ZeroCharge 零价请求：写 0 元预扣 + 结算（保留消耗记录与幂等键）。
func (a *App) billingV2ZeroCharge(reqID string, userID int, requestLogID int64, snapshotID int64) {
	st := a.BillingV2Store()
	acc, err := a.ensureBillingUserAccount(userID)
	if err != nil {
		return
	}
	if _, err := st.PreHold(reqID, acc.ID, 0); err != nil && !errors.Is(err, billingv2.ErrDuplicateKey) {
		return
	}
	if _, err := st.Settle(reqID, 0, billingv2.SettleDetail{RequestLogID: requestLogID, Note: "zero charge"}); err != nil &&
		!errors.Is(err, billingv2.ErrConflict) {
		return
	}
	a.writeRequestLogBillingV2(requestLogID, reqID, snapshotID, 0)
}

// accumKeyQuotaUsed 累加密钥已用额度并失效 auth 缓存（与旧路径同口径）。
func (a *App) accumKeyQuotaUsed(c *Client, charged float64) {
	if c == nil || c.KeyID <= 0 || charged <= 0 {
		return
	}
	a.DB.Exec("UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?", charged, c.KeyID)
	if kv := strOf(c.Key, "key_value"); kv != "" {
		a.l1.del("auth:" + kv)
		a.Redis.Del("auth:" + kv)
	}
}

// billingV2MarkLogFailed 标记 request_logs.billing_status='failed'（结算失败由
// 对账/恢复 Worker 兜底，不阻塞响应）。
func (a *App) billingV2MarkLogFailed(requestLogID int64, reqID string) {
	if a == nil || a.DB == nil || requestLogID <= 0 {
		return
	}
	if _, _, err := a.DB.Exec(
		"UPDATE request_logs SET billing_status = 'failed', idempotency_key = ? WHERE id = ?",
		"settle:"+reqID, requestLogID); err != nil && !isMissingColumnErr(err) {
		log.Printf("[billingv2] 标记 request_logs failed log_id=%d: %v", requestLogID, err)
	}
}

// writeRequestLogBillingV2 回写 request_logs 账单列（新列缺失时降级只写 cost）。
func (a *App) writeRequestLogBillingV2(requestLogID int64, reqID string, snapshotID int64, actualU int64) {
	if a == nil || a.DB == nil || requestLogID <= 0 {
		return
	}
	now := a.Now().Format("2006-01-02 15:04:05")
	var snapPtr any
	if snapshotID > 0 {
		snapPtr = snapshotID
	}
	if _, _, err := a.DB.Exec(
		"UPDATE request_logs SET computed_cost_u = ?, charged_u = ?, billing_status = 'settled', "+
			"price_snapshot_id = ?, settle_at = ?, idempotency_key = ?, cost = ? WHERE id = ?",
		actualU, actualU, snapPtr, now, "settle:"+reqID, microYuanFloat(actualU), requestLogID); err != nil && !isMissingColumnErr(err) {
		log.Printf("[billingv2] 回写 request_logs 账单列失败 log_id=%d: %v", requestLogID, err)
	}
}

// isMissingColumnErr 迁移未执行导致的未知列/表错误（发版窗口降级）。
func isMissingColumnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, s := range []string{"unknown column", "1054", "doesn't exist", "1146", "unknown table"} {
		if strings.Contains(strings.ToLower(msg), s) {
			return true
		}
	}
	return false
}

// billingChargeLegacy 旧扣费实现（billing_v2=0 回滚路径 / v2 前提不满足时）。
// 与阶段 6 前的 BillingCharge 行为一致：算价 → 折扣 → 扣余额（billingApply，
// 当 billing_v2 已开时 billingApply 也走新账本入账适配）→ 累加密钥额度 → 渠道收益。
func (a *App) billingChargeLegacy(c *Client, userID, sourceID, sourceKeyID int, model, fallbackModel string,
	tokens Usage, requestLogID int64, stream bool) float64 {
	price := a.BillingPrice(sourceID, model)
	if price == nil && fallbackModel != "" && fallbackModel != model {
		price = a.BillingPrice(sourceID, fallbackModel)
	}
	cost := BillingCost(price, BillingTokens{
		Prompt: tokens.Prompt, Completion: tokens.Completion, Cached: tokens.Cached,
	})
	usedExtra := a.UsedExtraTier(c, sourceID)
	freeModel := a.IsFreeModelAny(model, fallbackModel)
	factor := a.GrantPriceFactor(c, usedExtra) * a.paygTierFactorFor(sourceID)
	ownKey := a.IsOwnContributedKey(userID, sourceKeyID)
	ownerID := 0
	if src := a.SourceByID(sourceID); src != nil {
		ownerID = SourceOwnerID(src)
	}
	ownAccount := ownKey || (ownerID > 0 && ownerID == userID)
	if ownAccount {
		factor = PlatformFeeFactor
	}
	charged := roundTo(cost*factor, 6)
	if freeModel {
		charged = 0
	}
	a.writeRequestLogCost(requestLogID, cost)
	if cost <= 0 || charged <= 0 {
		if !freeModel {
			a.consumeTokenPlan(c, userID, tokens, sourceID, 0, model, 0, stream)
		}
		return 0
	}
	if ownAccount {
		a.billingApply(userID, -charged, "consume", "模型 "+model+" 平台服务费", "system", billingMeta{
			KeyID: c.KeyID, Model: model, SourceID: sourceID, Tokens: tokens, RequestLogID: requestLogID,
		}, stream)
		a.accumKeyQuotaUsed(c, charged)
		a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
		return charged
	}
	tier := keyTierOf(c)
	if src := a.SourceByID(sourceID); src != nil {
		if t := TierEffective(intOf(src, "tier")); t >= 0 && t <= TierMax {
			tier = t
		}
	}
	channel := a.pickBillingChannelForTier(c, tier)
	if channel == ChannelTokenPlan {
		a.consumeTokenPlan(c, userID, tokens, sourceID, charged, model, requestLogID, stream)
		a.accumKeyQuotaUsed(c, charged)
		a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
		return charged
	}
	a.billingApply(userID, -charged, "consume", "模型 "+model+" 调用消费", "system", billingMeta{
		KeyID: c.KeyID, Model: model, SourceID: sourceID, Tokens: tokens, RequestLogID: requestLogID,
	}, stream)
	a.accumKeyQuotaUsed(c, charged)
	a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
	return charged
}

// resolvePriceSnapshot 调 billingv2.Resolve 冻结本次价格快照（与旧计费口径对齐，不引入新定价规则）。
// 输入映射：UserTier = ClientTierLevel(c)；TargetTier = 实际源 api_sources.tier；OwnAccount = 自有账号或自建渠道；
// PlanFactor = 1.0（按量通道，套餐系数在套餐域）；FreeQuota 走旧 consumeTokenPlan，不在此；等级/跨档倍率表显式传入。
// 注意：Resolve 系数不含档位折扣 paygTierFactorFor，这里把档位折扣并入 PlanFactor 以让两套口径短期一致；
// 后续价格版本应把档位折扣固化进规则价，届时 PlanFactor 回到 1.0。详见 ADR 0006 §9。
func (a *App) resolvePriceSnapshot(c *Client, userID, sourceID int, model string, tokens Usage,
	freeModel, ownAccount bool, requestLogID int64) (*billingv2.PriceSnapshotView, error) {
	st := a.BillingV2Store()
	if st == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	userTier := ClientTierLevel(c)
	targetTier := 0
	if src := a.SourceByID(sourceID); src != nil {
		if t := intOf(src, "tier"); t >= 0 && t <= TierMax {
			targetTier = t
		}
	}
	planFactor := int64(1_000_000)
	// 档位折扣（6/7/7.5/8 折）并入 PlanFactor（见函数注释）
	if f := a.paygTierFactorFor(sourceID); f > 0 && f < 1 {
		planFactor = int64(roundTo(f*1_000_000, 0))
	}
	// 等级倍率：旧口径 GrantPriceFactor 用 usergrant.LevelFactor(level)（2026 起全 1.0）
	levelPct := int64(1_000_000)
	if level := intOf(c.User, "level"); level >= 0 {
		levelPct = int64(roundTo(usergrantLevelFactor(level)*1_000_000, 0))
	}
	// 跨档倍率表
	crossPct := int64(1_000_000)
	if span := targetTier - userTier; span > 0 {
		crossPct = int64(roundTo(CrossTierFactor(userTier, targetTier)*1_000_000, 0))
	}
	snap, err := billingv2.Resolve(st, a.Now, billingv2.SnapshotInput{
		RequestID:        "log:" + Itoa(int(requestLogID)),
		RequestLogID:     requestLogID,
		SourceID:         int64(sourceID),
		Model:            model,
		Pool:             "",
		At:               a.Now(),
		UserTier:         userTier,
		TargetTier:       targetTier,
		PlanFactor:       planFactor,
		OwnAccount:       ownAccount,
		FreeModel:        freeModel,
		Holidays:         a.BillingHolidays(),
		LevelFactors:     []int64{levelPct, levelPct, levelPct, levelPct},
		CrossTierFactors: []int64{1_000_000, crossPct, crossPct, crossPct},
		PeakHours:        billingPeakHours,
		Usage: billingv2.PriceUsage{
			Prompt:     int64(tokens.Prompt),
			Completion: int64(tokens.Completion),
			Cached:     int64(tokens.Cached),
		},
	})
	if err != nil {
		return nil, err
	}
	return billingv2.SnapshotView(snap)
}

// usergrantLevelFactor 等级倍率（与 app.GrantPriceFactor 同源函数），避免在该
// 文件直接 import usergrant 的循环。当前口径等级折扣全部 1.0。
func usergrantLevelFactor(level int) float64 {
	return 1.0
}
