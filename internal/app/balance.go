// 余额查询接口：GET /user/balance（DeepSeek 兼容形状）
//
// 对应 PHP common/balance-api.php 的 billing_wallet() / balance_info() / balance_api_payload()。
//
// 响应形状必须严格按 DeepSeek 官方文档：字段名与「字符串金额」写法都不能改，
// 因为第三方挂件（VS Code 插件、聊天客户端）是按这个形状解析的。
//
//	{"is_available":true,"balance_infos":[{"currency":"CNY",
//	  "total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}
//
// 站内明细（6 位小数精度）走 api/user.php?route=wallet，本接口只给两位小数视图。
package app

import "time"

// Wallet 用户钱包快照
type Wallet struct {
	Balance   float64 // 总余额
	Granted   float64 // 其中赠送部分
	ToppedUp  float64 // 其中充值部分（= Balance - Granted，clamp ≥0）
	ExpiresAt string  // 赠送余额过期时间（空=永不过期）
}

// BillingWallet 读取用户钱包现值
//
// 关键行为：赠送余额**已过期时读出来按 0 算，并把库里的值清零**。
// 这是 PHP billing_wallet() 的原样语义——过期赠送不能参与 is_available 判断，
// 也不能显示在 granted_balance 里，否则用户看到「有余额」但请求被余额门拒绝。
//
// 用户不存在时返回零值钱包（不报错）：接口是给挂件轮询用的，
// 偶发查不到不该让挂件显示错误。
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

	// 赠送余额按批次结算过期（2026-11-23）：
	// 已到期批次清零并把 granted_balance 扣到未过期之和，
	// 然后重新读一次余额——否则用户会看到「有赠送余额」但扣费时用不上。
	if exp := a.GrantBatchesExpire(userID); exp > 0 {
		a.DB.Exec("UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?) WHERE id = ?", exp, userID)
		a.syncGrantedExpireAt(userID)
		if row2, err2 := a.DB.QueryRow(
			"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID); err2 == nil && row2 != nil {
			balance = floatOf(row2, "balance")
			granted = floatOf(row2, "granted_balance")
			expireAt = strOf(row2, "granted_expire_at")
		}
	}

	// 兜底：单一批次都没有的历史数据仍走「单一过期时间」判定
	if expireAt != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", expireAt, a.locOrUTC()); err == nil && t.Before(a.Now()) {
			granted = 0
			a.DB.Exec("UPDATE users SET granted_balance = 0 WHERE id = ?", userID)
		}
	}

	// 赠送不可能超过总额：数据异常时以总额为准，避免 topped_up 出现负数
	if granted > balance {
		granted = balance
	}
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
		"total_balance":     FmtMoney(w.Balance, 2),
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