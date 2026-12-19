// 余额查询接口：GET /user/balance（DeepSeek 兼容形状，第三方挂件按此解析）。
// 字段名与「字符串金额」写法不能改：{"is_available":true,"balance_infos":[
// {"currency":"CNY","granted_balance":"10.00","topped_up_balance":"100.00"}]}
// 站内明细（6 位小数）走 api/user?route=wallet，本接口只给两位小数视图。
package app

import "time"

// Wallet 用户钱包快照
type Wallet struct {
	Balance   float64 // 总余额
	Granted   float64 // 其中赠送部分
	ToppedUp  float64 // 其中充值部分（= Balance - Granted，可为负）
	ExpiresAt string  // 赠送余额过期时间（空=永不过期）
}

// BillingWallet 读取用户钱包现值：过期赠送按 0 算并清零（PHP billing_wallet 原样语义），
// 否则用户看到「有余额」却被余额门拒绝。用户不存在返回零值钱包，不报错。
func (a *App) BillingWallet(userID int) Wallet {
	if userID <= 0 {
		return Wallet{}
	}
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		return Wallet{}
	}

	balance := floatOf(row, "balance")
	granted := floatOf(row, "granted_balance")
	expireAt := strOf(row, "granted_expire_at")

	// 赠送余额按批次结算过期：结算会真从余额里扣并写 type=grant_expire 流水
	//（旧实现只减 granted_balance，等于把赠送额自动转正成充值余额）。
	// 结算后必须重读，否则返回的仍是「有赠送、余额没减」的旧值。
	if exp := a.expireGrantBatchesInto(userID); exp > 0 {
		if row2, err2 := a.DB.QueryRow(
			"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID); err2 == nil && row2 != nil {
			balance = floatOf(row2, "balance")
			granted = floatOf(row2, "granted_balance")
			expireAt = strOf(row2, "granted_expire_at")
		}
	}

	// 兜底：没有批次的历史数据按单一过期时间判定，同样必须真扣余额。
	// 幂等由 settleLegacyGrantedExpiry 的 granted_balance > 0 条件保证。
	if expireAt != "" && granted > 0 {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", expireAt, a.locOrUTC()); err == nil && t.Before(a.Now()) {
			if a.settleLegacyGrantedExpiry(userID) > 0 {
				if row2, err2 := a.DB.QueryRow(
					"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID); err2 == nil && row2 != nil {
					balance = floatOf(row2, "balance")
					granted = floatOf(row2, "granted_balance")
					expireAt = strOf(row2, "granted_expire_at")
				}
			} else {
				// 结算没扣到钱（并发已结算 / 本来就没有赠送）：只按展示口径清零，
				// 不再写库——写库那一步已由结算函数负责，避免两处各改一次。
				granted = 0
			}
		}
	}

	// 充值余额 = 总额 − 赠送，允许为负：负值就是欠款，不能抹成 0。
	if granted < 0 {
		granted = 0
	}

	return Wallet{
		Balance:   balance,
		Granted:   granted,
		ToppedUp:  balance - granted,
		ExpiresAt: expireAt,
	}
}

// BalanceInfo 单条币种余额：赠送之外的部分即充值余额
func BalanceInfo(w Wallet) map[string]any {
	return map[string]any{
		"currency":          "CNY",
		"granted_balance":   FmtMoney(w.Granted, 2),
		"topped_up_balance": FmtMoney(w.ToppedUp, 2),
	}
}

// BalanceAPIPayload 组装 /user/balance 响应体
//
// 超级密钥（未绑定用户）不挂钱包：不受余额限制，故 is_available 恒真、金额报 0。
// 普通密钥：余额 > 0 **或** 计费未强制时可用——计费开关关闭时余额为 0 也能用，
// 这一点早期实现漏了，导致关掉计费后挂件仍显示「余额不足」。
func (a *App) BalanceAPIPayload(c *Client) map[string]any {
	userID := BillingUserID(c)
	if userID <= 0 {
		return map[string]any{
			"is_available":  true,
			"balance_infos": []any{BalanceInfo(Wallet{})},
		}
	}
	w := a.BillingWallet(userID)
	return map[string]any{
		"is_available":  w.Balance > 0 || !a.BillingEnforced(),
		"balance_infos": []any{BalanceInfo(w)},
	}
}
