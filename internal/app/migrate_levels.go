// 用户等级从「五级」压缩为「四级」的数据迁移（2026-11-27）。
//
// 为什么单独成文件：等级压缩是一次性的语义变更，与 migrate.go 的
// 「只增列」纪律不同——它要**改写既有数据**（users.level 的值），
// 风险等级更高，必须独立、可审计、可回滚，不能混进常规列迁移里。
//
// 映射关系（旧 → 新）：
//
//	0 初级  → 0 初级   （不变）
//	1 中级  → 1 中级   （不变）
//	2 高级  → 2 高级   （不变）
//	3 赞助  → 2 高级   （空档合并：原「赞助」仅影响折扣、无独立权限）
//	4 特权  → 3 最高   （顶格）
//
// 为什么不把 3 赞助 合并到 3 最高：赞助在代码里没有反代权限
// （门槛是 level>=4），若升到 3 会**凭空获得反代权限**，属于提权。
// 合并到 2 高级 只会让折扣从 0.7 变 0.8（略贵），方向安全。
//
// 幂等性：以 settings 标记 level_compact_v1 为准，只跑一次。
// 不依赖 users.level 的当前值判断（重复跑会把 3 最高 再映射错），
// 这是本迁移与「按值判断」方案的关键区别。
package app

// levelCompactMarkKey settings 键：等级压缩迁移是否已完成
const levelCompactMarkKey = "level_compact_v1"

// levelCompactSQL 等级压缩的**单条** UPDATE 语句
//
// 为什么必须写成一条 CASE WHEN，而不是分两步 UPDATE：
//
// 分两步会二次命中。以「先 4→3、再 3→2」为例：
//
//	步骤1: UPDATE ... SET level=3 WHERE level=4   → 原「特权」用户变成 3
//	步骤2: UPDATE ... SET level=2 WHERE level=3   → **刚变 3 的原特权也被降成 2**
//
// 反过来「先 3→2、再 4→3」看似可行，但它把正确性押在「执行顺序」上——
// 将来有人调整这两行的先后、或改成遍历 map（Go 的 map 遍历顺序随机），
// 就会静默出错，而且**没有任何报错**，只是用户等级悄悄错了。
//
// CASE WHEN 是单条语句、原子生效，每个用户的原值只被读取一次，
// 从根本上消除顺序依赖。这也是本迁移不按「先改数据再落标记」以外的
// 任何假设来设计的原因。
//
// WHERE level IN (3,4) 而不是全表更新：只碰需要改的行，
// 既省锁又让 rowsAffected 直接等于「实际调整的用户数」，日志可读。
const levelCompactSQL = "UPDATE users SET level = CASE level " +
	"WHEN 4 THEN 3 " + // 特权 → 最高
	"WHEN 3 THEN 2 " + // 赞助 → 高级（空档合并，不提权）
	"ELSE level END " +
	"WHERE level IN (3, 4)"

// MigrateLevelCompact 执行等级压缩迁移（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响用户数, 错误)。
//
// 调用点：启动时在 schemaMigrations 之后（列必须先存在）。
//
// 幂等性：以 settings 标记 level_compact_v1 为准，只跑一次。
// 标记在数据改成功后写入；若写标记失败，下次启动会重跑本语句——
// 重跑时库里已无 3/4（都被改成 0/1/2），WHERE 命中 0 行，天然幂等。
func (a *App) MigrateLevelCompact() (bool, int64, error) {
	// 已完成则直接返回（正常路径，每次启动走这里）
	if a.SettingGet(levelCompactMarkKey, "") == "1" {
		return false, 0, nil
	}

	// mydb.Pool.Exec 返回 (rowsAffected, lastInsertID, error)，**affected 在前**。
	// 与 database/sql 的两返回值不同——这里只需要 rowsAffected。
	// 原注释把顺序写反，取值也随之写反：UPDATE 的 lastInsertID 恒为 0，
	// 于是迁移日志里「改了几行」永远是 0。
	affected, _, err := a.DB.Exec(levelCompactSQL)
	if err != nil {
		// 失败即中止且不写标记：下次启动重试（语句本身幂等）。
		return true, 0, err
	}

	// 数据改完才落标记。写标记失败不影响正确性（下次重跑命中 0 行），
	// 但记日志便于运维知晓「为什么每次启动都看到迁移日志」。
	if err := a.SettingPut(levelCompactMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
