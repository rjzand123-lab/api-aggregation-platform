// 源档位「反代」并入最高档的数据迁移（2026-12-03）。
//
// 背景：反代渠道曾是独立的第五档（api_sources.tier=4），权限上从
// 2026-11-27 起已等同最高档（TierEffective 把 4 折成 3）。2026-12-03
// 需求方明确「反代渠道都直接改成最高就行了，不需要设置一个档位」，
// 于是连这个值本身也停用：源档位只有 0/1/2/3 四档。
//
// 为什么必须做数据迁移而不是只改代码：
//
//	- 前端下拉不再有「反代」项，管理员编辑一个 tier=4 的源时，
//	  下拉框没有对应选项 → 保存时被夹成 3，但**在保存之前**，
//	  列表页显示的仍是「最高（反代）」这个已经不存在的档位名；
//	- 任何按 `tier > 3` 判定的地方（含第三方脚本、后台筛选）都会
//	  把存量 4 当成异常值；
//	- 统一成 3 之后，TierEffective 的兼容分支只剩「迁移没跑完」这一种
//	  可能，语义清晰。
//
// 幂等性：以 settings 标记 tier_relay_merge_v1 为准，只跑一次。
// 重跑时 WHERE tier=4 命中 0 行，天然幂等（与等级压缩迁移同一范式）。
package app

// tierRelayMergeMarkKey settings 键：反代档位合并迁移是否已完成
const tierRelayMergeMarkKey = "tier_relay_merge_v1"

// MigrateTierRelayToMax 把存量 api_sources.tier=4 改写为 3（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响源数, 错误)。
//
// 只改 api_sources 一张表：client_keys.key_tiers 是位掩码，bit3 早已是
// 「最高」，不存在 bit4 的历史脏数据（bit4 现为专享位，见 TierExclusiveBit，
// 存量已核对无冲突）。user_extra_grant_batches.tier_mask 同理。
func (a *App) MigrateTierRelayToMax() (bool, int64, error) {
	// 已完成则直接返回（正常路径，每次启动走这里）
	if a.SettingGet(tierRelayMergeMarkKey, "") == "1" {
		return false, 0, nil
	}

	// 数据改完才落标记：写标记失败不影响正确性（下次重跑命中 0 行）。
	// 返回顺序是 (affected, lastInsertID, err)：affected 在前。
	// 原写作 `_, affected` 取到的是 lastInsertID（UPDATE 恒为 0），
	// 于是「改写了几行」永远报 0，迁移是否真的动过数据无从判断。
	affected, _, err := a.DB.Exec("UPDATE api_sources SET tier = ? WHERE tier = ?", TierMax, TierRelay)
	if err != nil {
		return true, 0, err
	}
	if err := a.SettingPut(tierRelayMergeMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
