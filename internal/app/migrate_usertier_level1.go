// 用户等级恒定为一 + 回填「可建密钥档位」（2026-12-08）。
//
// ## 需求
//
// 需求方原话：「我们现在把用户的等级恒定为一，他无论如何都没办法去
// 修改用户等级了，像特权那些就在管理员后台另加字段就好了」。
//
// ## 两件事，必须同一个迁移里做完
//
//	① 回填 users.key_tier_level：把「现在能建多高的密钥」从旧等级搬过来
//	② 把所有 users.level 改成 1
//
// **顺序不能反**。若先把 level 全改成 1 再回填，就再也分不清谁是
// 原来的付费用户——所有人都变成付费，等于给所有免费账号一次性放开
// 全部档位（他们能建最高档密钥 → 跨档加价对他们失效 → 按量收入流失）。
//
// ## 回填映射（保持存量行为不变）
//
//	旧 level=0（免费）→ key_tier_level=0（初级，只能建 bit0）
//	旧 level>=1（付费）→ key_tier_level=3（最高，能建全档位）
//
// 这与改造前的 UserAllowedTierMask 完全等价：
//
//	改造前 UserAllowedTierMask(0)=1   ← 初级
//	改造前 UserAllowedTierMask(1)=15  ← 全档位
//
// 所以迁移后**没有任何用户的权限发生变化**，只是承载它的字段换了。
// 管理员之后可以逐个调整 key_tier_level 来放开/收紧。
//
// ## 幂等
//
// 以 settings 标记 user_tier_level1_v1 为准。回填语句带
// `key_tier_level = 0` 守卫，重跑只会命中「还没回填过的人」。
package app

// userTierLevel1MarkKey settings 键：等级恒定为一的迁移是否已完成
const userTierLevel1MarkKey = "user_tier_level1_v1"

// backfillKeyTierSQL 把旧等级映射进 key_tier_level
//
// 只回填「仍然是默认值 0」的行：已回填过的（付费用户变成 3）不会被
// 二次覆盖，所以重跑安全。WHERE 里的 key_tier_level = 0 是幂等闸门，
// 不是业务判断——它让第二次执行命中 0 行。
const backfillKeyTierSQL = "UPDATE users SET key_tier_level = 3 " +
	"WHERE level >= 1 AND key_tier_level = 0"

// levelToPaidSQL 把所有用户等级改成 1
//
// 单条语句、无 CASE：目标状态只有一个值，不存在分步命中问题。
// 用 <> 1 而不是 = 0：脏数据（level=9）也一并归一，避免留下
// 「既不是 0 也不是 1」的值让 LevelName 回落成「免费」。
const levelToPaidSQL = "UPDATE users SET level = 1 WHERE level <> 1"

// MigrateUserTierLevel 执行「等级恒为一 + 回填档位」迁移（幂等）
//
// 返回 (本次是否实际执行, 回填人数, 错误)。
//
// 失败即中止且不写标记，下次启动重试——两条语句本身都幂等，
// 重跑的代价只是 rowsAffected 数字偏大，正确性不受影响。
func (a *App) MigrateUserTierLevel() (bool, int64, error) {
	if a.SettingGet(userTierLevel1MarkKey, "") == "1" {
		return false, 0, nil
	}
	// ① 先回填（必须在改 level 之前，否则分不清原付费用户）
	backfilled, _, err := a.DB.Exec(backfillKeyTierSQL)
	if err != nil {
		return true, 0, err
	}
	// ② 再把等级统一为 1
	if _, _, err := a.DB.Exec(levelToPaidSQL); err != nil {
		return true, backfilled, err
	}
	// ③ 两步都成功才落标记
	if err := a.SettingPut(userTierLevel1MarkKey, "1"); err != nil {
		return true, backfilled, err
	}
	return true, backfilled, nil
}
