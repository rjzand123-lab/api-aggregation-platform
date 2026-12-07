// 用户等级从「四级」压缩为「两级」的数据迁移（2026-12-04）。
//
// 为什么单独成文件：与 migrate_levels.go 的等级压缩同理——它**改写既有
// 数据**（users.level 的值），风险高于「只增列」的常规迁移，必须独立、
// 可审计、可回滚。
//
// 映射关系（旧四级 → 新两级）：
//
//	0 初级  → 0 免费（不变）
//	1 中级  → 1 付费
//	2 高级  → 1 付费
//	3 最高  → 1 付费
//
// ## 为什么除 0 之外全部归为「付费」
//
// 旧四级里 1/2/3 都意味着「用户曾经买过档位包」——档位包的发放逻辑
// （productdeliver.go 里当时还存在的 raiseUserLevel）只在付费成功后调用。所以
// 有 1/2/3 等级的人要么付过钱、要么是管理员手工提的（同样属于
// 需要保留权限的账号）。把他们降成「免费」会让这些人突然失去
// 模型权限，属于破坏性变更。
//
// 归为「付费」的方向是安全的：他们本来就在付费档的权限范围内。
//
// ## 为什么与 level_compact_v1 分开标记
//
// 那两个迁移的顺序不能合并成一条 SQL：level_compact 把 4→3、3→2，
// 而本迁移把 1/2/3→1。若合并，先跑哪一半都会吃掉另一半的输入。
// 分成两个独立标记、两条独立语句，各自幂等，顺序也无关紧要：
//
//	若 level_compact 先跑：4→3、3→2，然后本迁移把 1/2/3→1（正确）
//	若本迁移先跑：1/2/3→1，然后 level_compact 的 WHERE level IN (3,4)
//	             命中 0 行（因为已经没有 3/4 了），也正确
//
// 两种情况的结果都是「0 免费 / 1 付费」，所以顺序无关。
package app

// levelBinaryMarkKey settings 键：两级压缩迁移是否已完成
const levelBinaryMarkKey = "level_binary_v1"

// levelBinarySQL 两级压缩的**单条** UPDATE 语句
//
// 与 levelCompactSQL 同样用 CASE WHEN 单条原子生效，理由见那个文件的
// 注释（分步 UPDATE 会二次命中，且把正确性押在执行顺序上）。
//
// WHERE level >= 1：只碰需要改的行，rowsAffected 直接等于实际调整人数。
// 用 >= 1 而不是 IN (1,2,3)：万一有脏数据（比如 level=9），也一并归到
// 付费档，而不是留一个「不是 0 也不是 1」的值让 LevelName 回落成「免费」。
const levelBinarySQL = "UPDATE users SET level = 1 WHERE level >= 1"

// MigrateLevelBinary 执行两级压缩迁移（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响用户数, 错误)。
//
// 调用点：启动时在 MigrateLevelCompact 之后（四级压缩先归一，
// 本迁移再压成两级）。
//
// 幂等性：以 settings 标记 level_binary_v1 为准。标记在数据改成功后
// 写入；若写标记失败，下次启动重跑本语句时 WHERE 命中 0 行
// （因为已经没有 level >= 1 之外的值了…… 不，重跑会命中所有付费用户）。
//
// **所以这里必须特别说明重跑的代价**：若标记写入失败而数据已改，
// 下次启动会再执行一次 UPDATE users SET level = 1 WHERE level >= 1，
// 影响行数等于当前所有付费用户数。结果**仍然正确**（他们的 level
// 本来就是 1），只是 rowsAffected 会虚高、日志数字不准。
// 这是刻意接受的：正确性优先于日志好看，而修正它需要额外的
// 「先读再判」逻辑，那会引入并发窗口。
func (a *App) MigrateLevelBinary() (bool, int64, error) {
	// 已完成则直接返回（正常路径，每次启动走这里）
	if a.SettingGet(levelBinaryMarkKey, "") == "1" {
		return false, 0, nil
	}

	// mydb.Pool.Exec 返回 (rowsAffected, lastInsertID, error)，**affected 在前**。
	// 与 database/sql 的两返回值不同——这里只需要 rowsAffected。
	// 原注释把顺序写反，取值也随之写反：UPDATE 的 lastInsertID 恒为 0，
	// 于是迁移日志里「改了几行」永远是 0。
	affected, _, err := a.DB.Exec(levelBinarySQL)
	if err != nil {
		// 失败即中止且不写标记：下次启动重试（语句本身幂等）。
		return true, 0, err
	}

	// 数据改完才落标记。
	if err := a.SettingPut(levelBinaryMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
