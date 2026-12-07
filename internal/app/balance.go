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

	// 赠送余额按批次结算过期（2026-11-23 / 2026-12-07 修，审查 #1）。
	//
	// 旧实现只把 granted_balance 减掉、balance 一分不动，于是「到期那一刻」
	// 等于把未用完的赠送额自动转正成永久充值余额（钱包页 ToppedUp 直接把它
	// 显示成「充值余额」）。现在结算会**真的从余额里扣**，并写一条
	// type=grant_expire 的流水，详见 grantbatch_part3.go。
	//
	// 结算后必须重读一次：否则本次返回的仍是「有赠送余额、余额没减」的旧值，
	// 用户会看到自己能用的额度比实际多。
	if exp := a.expireGrantBatchesInto(userID); exp > 0 {
		if row2, err2 := a.DB.QueryRow(
			"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID); err2 == nil && row2 != nil {
			balance = floatOf(row2, "balance")
			granted = floatOf(row2, "granted_balance")
			expireAt = strOf(row2, "granted_expire_at")
		}
	}

	// 兜底：连一条批次都没有的历史数据仍走「单一过期时间」判定。
	//
	// 这条路径同样必须**真扣余额**（旧实现只 SET granted_balance = 0，到期
	// 赠送额留在 balance 里继续可用，与 #1 是同一个洞）。幂等由
	// settleLegacyGrantedExpiry 内部的 granted_balance > 0 条件保证：重复调用
	// 影响 0 行，不会二次扣减。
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
