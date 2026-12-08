// 计费方式上线时的一次性回填（2026-12-08）。
//
// ## 为什么需要回填
//
// 在 billing_mode 出现之前，「锁定档位」（tier_locked=1）在通道判定里等于
// 「这次走余额」（见 billingchannel.go 的 ②）。锁定本身是**权限**语义，
// 却顺带决定了扣费口袋 —— 一个控件干两件事，正是需求方感到
// 「自动化切换不对劲」的根源。
//
// 上线后 tab 成为唯一的口袋开关，旧规则退化为「自动模式下的兼容分支」。
// 为了让这些密钥的扣费口袋保持与上线前完全一致，把它们显式写成
// 「按量付费」（1）：升级前后都走余额，谁也不突然换口袋。
//
// ## 幂等
//
// 只改 billing_mode=0 的行；跑第二遍时匹配 0 行。settings 标记
// billing_mode_v1 只用于打日志与跳过重复执行，正确性不依赖它。
//
// ## 落在什么顺序上
//
// 排在 MigrateKeyTierSingle 之后：它读的 tier_locked / key_tiers 都是
// 权限列的最终形态，不会因为别的迁移改值而回填错口袋。
package app

// billingModeMarkKey settings 键：计费方式回填是否已完成
const billingModeMarkKey = "billing_mode_v1"

// billingModeBackfillSQL 锁定档位的密钥 → 按量付费（保持升级前的扣费口袋）
const billingModeBackfillSQL = `UPDATE client_keys SET billing_mode = 1
WHERE tier_locked = 1 AND billing_mode = 0`

// MigrateBillingMode 回填计费方式（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响密钥数, 错误)。
//
// 返回 int64 而不是 int：mydb 的 Exec 直接给 int64（与 MigrateKeyTierSingle
// 保持一致），转来转去只会在日志里多一层四舍五入的疑心。
func (a *App) MigrateBillingMode() (bool, int64, error) {
	if a.SettingGet(billingModeMarkKey, "") == "1" {
		return false, 0, nil
	}
	affected, _, err := a.DB.Exec(billingModeBackfillSQL)
	if err != nil {
		// 失败即中止且不写标记：语句本身幂等，下次启动重试
		return true, 0, err
	}
	if err := a.SettingPut(billingModeMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
