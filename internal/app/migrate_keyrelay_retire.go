// 「反代密钥类型」退场的收尾迁移（2026-12-12，幂等，只跑一次）。
package app

// keyRelayRetireMarkKey settings 键：反代密钥类型是否已退场
const keyRelayRetireMarkKey = "key_relay_retire_v1"

// keyRelayRetireSQL 把 key_type=6 的行改写成常规类型（顺带补纯反代行的档位）
//
// **key_type 必须写在 key_tiers 前面**：MySQL 单表 UPDATE 的 SET 从左到右
// 求值，后一个表达式看到的是前一个已改好的值。若先改 key_tiers，
// 下面的 CASE 就会拿「补成 8 之后」的值去推类型，逻辑依赖巧合而非本意。
const keyRelayRetireSQL = `UPDATE client_keys
SET key_type = CASE key_tiers
      WHEN 1 THEN 0
      WHEN 2 THEN 1
      WHEN 4 THEN 2
      WHEN 7 THEN 3
      ELSE 4
    END,
    key_tiers = CASE WHEN key_tiers = 0 THEN 8 ELSE key_tiers END
WHERE key_type = 6`

// MigrateKeyRelayRetire 清掉「反代密钥类型」历史标记（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响密钥数, 错误)。
func (a *App) MigrateKeyRelayRetire() (bool, int64, error) {
	if a.SettingGet(keyRelayRetireMarkKey, "") == "1" {
		return false, 0, nil
	}
	affected, _, err := a.DB.Exec(keyRelayRetireSQL)
	if err != nil {
		// 失败不落标记：下次启动重试（语句本身幂等）
		return true, 0, err
	}
	if err := a.SettingPut(keyRelayRetireMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
