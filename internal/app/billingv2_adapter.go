// 阶段 6 账本适配：app 包 ↔ internal/app/billingv2（µ 元整数账本）。
// 职责：惰性构造 billingv2.Store / 价格存储（同一连接池）；billing_v2 开关（0=旧路径，1=请求扣费走新账本 PreHold → Settle/Release）；
// 用户账户 ensure（首次创建时把 users.balance 以期初调整分录记入账本）；镜像同步（账本 available_u + frozen_u 换算成元写回
// users.balance）；入账类（充值/赠送/退款/调整/渠道收益）走账本 adjust 分录；双写流水（旧 balance_logs + 长期 balance_logs_v2）。
// 金额运算全部 int64 µ 元；float 只出现在旧接口签名与显示边界（yuanMicro / microYuanFloat）。详见 ADR 0006 §9、§10。
package app

import (
	"errors"
	"log"
	"strings"
	"time"

	"aiapigo/internal/app/billingv2"
	"aiapigo/internal/app/money"
	"aiapigo/internal/app/tokenplan"
)

// settings 键
const (
	// SettingBillingV2 账本 v2 开关："1"=请求扣费走新账本；"0"/缺省=旧路径。
	SettingBillingV2 = "billing_v2"
	// settingBillingV2LegacyLogs 双写旧 balance_logs 开关（默认 1）；"0"=只写 v2。
	settingBillingV2LegacyLogs = "billing_v2_legacy_logs"
)

// BillingV2Enabled 请求扣费是否走新账本（billing_v2 开关）。
func (a *App) BillingV2Enabled() bool {
	if a == nil {
		return false
	}
	return strings.TrimSpace(a.SettingGet(SettingBillingV2, "0")) == "1"
}

// billingV2LegacyLogsEnabled 是否双写旧 balance_logs（默认开，回滚期兼容读）。
func (a *App) billingV2LegacyLogsEnabled() bool {
	return strings.TrimSpace(a.SettingGet(settingBillingV2LegacyLogs, "1")) != "0"
}

// BillingV2Store 惰性构造账本存储（连接池就绪后）。
func (a *App) BillingV2Store() *billingv2.Store {
	if a == nil || a.DB == nil {
		return nil
	}
	if a.bv2Store == nil {
		a.bv2Store = billingv2.NewStore(a.DB)
	}
	return a.bv2Store
}

// BillingV2PriceStore 价格存储（*billingv2.Store 同时实现 PriceStore）。
func (a *App) BillingV2PriceStore() *billingv2.Store { return a.BillingV2Store() }

// TokenPlanStore 套餐域存储（MySQL 实现）。
func (a *App) TokenPlanStore() tokenplan.Store {
	if a == nil || a.DB == nil {
		return nil
	}
	if a.tpStore == nil {
		a.tpStore = tokenplan.NewSQLStore(a.DB)
	}
	return a.tpStore
}

// TokenPlanService 套餐域服务。
func (a *App) TokenPlanService() *tokenplan.Service {
	st := a.TokenPlanStore()
	if st == nil {
		return nil
	}
	if a.tpSvc == nil {
		a.tpSvc = tokenplan.NewService(st)
	}
	return a.tpSvc
}

// ---- µ 元 ↔ 元边界转换（仅此文件做真实金额的 float 边界） ----

// yuanMicro 元（float，旧接口）→ µ 元整数（6 位小数四舍五入）。仅旧入参兼容用。
func yuanMicro(yuan float64) (int64, error) {
	if yuan == 0 {
		return 0, nil
	}
	return money.Micro(formatFloatFixed(yuan, 6))
}

// microYuanStr µ 元 → 「元」十进制字符串（6 位小数；写旧 decimal 列/展示）
func microYuanStr(u int64) string { return money.Format(u) }

// microYuanFloat µ 元 → float 元（旧字段展示/旧函数返回边界）
func microYuanFloat(u int64) float64 {
	return parseFloatLoose(money.Format(u))
}

// ---- 账户 ----

// ensureBillingUserAccount 确保用户账本账户存在。
//
// 首次创建且账本净额为 0 时，读 users.balance（元）记一笔期初 adjust 分录
// （幂等键 bootstrap:user:<id>），使账本净额 == 用户余额。已有分录（净额≠0）
// 或余额为 0 时不写入。返回账户（最新快照）。
func (a *App) ensureBillingUserAccount(userID int) (*billingv2.Account, error) {
	if userID <= 0 || a.DB == nil {
		return nil, errUserNotFound
	}
	st := a.BillingV2Store()
	if st == nil {
		return nil, errUserNotFound
	}
	acc, err := st.GetAccountByOwner(billingv2.OwnerUser, int64(userID))
	if err == nil && acc != nil {
		return acc, nil
	}
	if err != nil && !errors.Is(err, billingv2.ErrNotFound) {
		return nil, err
	}
	acc, err = st.EnsureAccount(billingv2.OwnerUser, int64(userID))
	if err != nil {
		return nil, err
	}
	sum, serr := st.AccountLedgerSum(acc.ID)
	if serr != nil {
		return acc, serr
	}
	if sum != 0 {
		return acc, nil
	}
	row, qerr := a.DB.QueryRow("SELECT balance FROM users WHERE id = ?", userID)
	if qerr != nil || row == nil {
		return acc, nil
	}
	openU, merr := money.Micro(strOf(row, "balance"))
	if merr != nil || openU == 0 {
		return acc, nil
	}
	if _, _, err := st.Adjust(billingv2.AdjustInput{
		AccountID:      acc.ID,
		EntryType:      billingv2.EntryAdjust,
		AmountU:        openU,
		IdempotencyKey: "bootstrap:user:" + Itoa(userID),
		MetaJSON:       `{"reason":"opening_balance_from_users_balance"}`,
		Operator:       "system",
	}); err != nil {
		if !errors.Is(err, billingv2.ErrDuplicateKey) {
			return acc, err
		}
	}
	if acc2, gerr := st.GetAccount(acc.ID); gerr == nil {
		acc = acc2
	}
	return acc, nil
}

// syncUserBalanceFromLedger 把账本账户余额（available + frozen）写回
// users.balance（旧读路径兼容镜像）。账本是权威；镜像失败只记日志。
func (a *App) syncUserBalanceFromLedger(userID int, acc *billingv2.Account) {
	if a == nil || a.DB == nil || userID <= 0 || acc == nil {
		return
	}
	bal := microYuanStr(acc.TotalU())
	if _, _, err := a.DB.Exec("UPDATE users SET balance = ? WHERE id = ?", bal, userID); err != nil {
		log.Printf("[billingv2] 同步 users.balance 镜像失败 user=%d bal=%s: %v", userID, bal, err)
	}
}

// ---- 入账类（充值/赠送/退款/调整/渠道收益） ----

// entryTypeOfBalanceType 旧 balance_logs.type → 账本 entry_type。
func entryTypeOfBalanceType(typ string) string {
	switch typ {
	case "recharge":
		return billingv2.EntryRecharge
	case "refund":
		return billingv2.EntryRefund
	case "consume", "consume_uncovered":
		return billingv2.EntrySettle
	default:
		// grant/checkin/register/invite/user_source_reward/adjust/... 均按 adjust 入账
		return billingv2.EntryAdjust
	}
}

// ledgerApplyV2 旧 billingApply 的新账本适配（入账类）。
//
// 语义保持：delta>0 入账，delta<0 扣减（余额下限 0，allowNegative 时
// -MaxNegativeBalanceYuan）；幂等键每次调用唯一（与旧表逐次 INSERT 一致）；
// 账户变动写账本 adjust 分录 → 回写 users.balance 镜像 → 双写流水。
func (a *App) ledgerApplyV2(userID int, delta float64, typ, remark, operator string, meta billingMeta, allowNegative bool) error {
	if userID <= 0 || a.DB == nil {
		return errUserNotFound
	}
	deltaU, err := yuanMicro(roundTo(delta, 6))
	if err != nil {
		return err
	}
	st := a.BillingV2Store()
	acc, err := a.ensureBillingUserAccount(userID)
	if err != nil {
		return err
	}
	if deltaU < 0 {
		want := -deltaU
		floor := int64(0)
		if allowNegative {
			if f, ferr := yuanMicro(MaxNegativeBalanceYuan); ferr == nil {
				floor = -f
			}
		}
		if acc.AvailableU-want < floor {
			return &insufficientBalanceError{Want: -delta, Got: microYuanFloat(acc.AvailableU), Floor: balanceFloorFor(allowNegative)}
		}
	}
	key := "apply:" + typ + ":" + Itoa(userID) + ":" + Itoa(int(time.Now().UnixNano()))
	e, _, err := st.Adjust(billingv2.AdjustInput{
		AccountID:      acc.ID,
		EntryType:      entryTypeOfBalanceType(typ),
		AmountU:        deltaU,
		IdempotencyKey: key,
		MetaJSON:       `{"type":"` + truncateUTF8(typ, 32) + `","remark":"` + truncateUTF8(remark, 100) + `"}`,
		Operator:       operator,
	})
	if err != nil {
		log.Printf("billing: 新账本入账失败 user_id=%d type=%s delta_u=%d: %v", userID, typ, deltaU, err)
		return err
	}
	acc2, gerr := st.GetAccount(acc.ID)
	if gerr != nil {
		return gerr
	}
	a.syncUserBalanceFromLedger(userID, acc2)
	a.insertBalanceLogs(userID, typ, deltaU, acc2.AvailableU, -minFloat(maxFloat(meta.GrantPart, 0), absFloat(meta.GrantPart)),
		remark, operator, meta, e, key)
	return nil
}

// insertBalanceLogs 写流水：旧 balance_logs（兼容读，可关闭）+ balance_logs_v2（长期）。
func (a *App) insertBalanceLogs(userID int, typ string, deltaU, balanceAfterU int64, grantPart float64,
	remark, operator string, meta billingMeta, e *billingv2.Entry, key string) {
	if a == nil || a.DB == nil {
		return
	}
	var keyID any
	if meta.KeyID > 0 {
		keyID = meta.KeyID
	}
	var srcID any
	if meta.SourceID > 0 {
		srcID = meta.SourceID
	}
	var logID any
	if meta.RequestLogID > 0 {
		logID = meta.RequestLogID
	}
	amountYuan := microYuanStr(deltaU)
	balAfterYuan := microYuanStr(balanceAfterU)
	if a.billingV2LegacyLogsEnabled() {
		if _, _, err := a.DB.Exec(
			"INSERT INTO balance_logs "+
				"(user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id, "+
				" prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator) "+
				"VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			userID, keyID, typ, amountYuan, balAfterYuan, roundTo(absFloat(grantPart), 6),
			truncateUTF8(meta.Model, 100), srcID,
			maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
			logID, truncateUTF8(remark, 200), truncateUTF8(operator, 50)); err != nil {
			log.Printf("billing: 写 balance_logs 失败 user_id=%d type=%s amount_u=%d: %v", userID, typ, deltaU, err)
		}
	}
	var entryID any
	var frozenDeltaU int64
	if e != nil {
		entryID = e.ID
		frozenDeltaU = e.FrozenDeltaU
	}
	if _, _, err := a.DB.Exec(
		"INSERT INTO balance_logs_v2 "+
			"(user_id, client_key_id, type, amount_u, balance_after_u, frozen_delta_u, grant_part, model, source_id, "+
			" prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator, idempotency_key, ledger_entry_id, request_id) "+
			"VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		userID, keyID, typ, deltaU, balanceAfterU, frozenDeltaU, roundTo(absFloat(grantPart), 6),
		truncateUTF8(meta.Model, 100), srcID,
		maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
		logID, truncateUTF8(remark, 200), truncateUTF8(operator, 50), key, entryID, nil); err != nil {
		if !strings.Contains(err.Error(), "doesn't exist") {
			log.Printf("billing: 写 balance_logs_v2 失败 user_id=%d type=%s: %v", userID, typ, err)
		}
	}
}

// MicroYuanFloat 导出给 httpsrv：µ 元 → float 元（读接口展示边界）
func MicroYuanFloat(u int64) float64 { return microYuanFloat(u) }

// ParseInt64 十进制字符串 → int64（不能解析返回 0）
func ParseInt64(s string) int64 {
	n := int64(0)
	neg := false
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if s[0] == '-' {
		neg = true
		s = s[1:]
	} else if s[0] == '+' {
		s = s[1:]
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}
