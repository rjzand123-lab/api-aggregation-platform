// 密钥档位从「多档位掩码」收敛为「单档位」的数据迁移（2026-12-04）。
//
// ## 为什么单独成文件
//
// 它**改写既有数据**（client_keys.key_tiers 的值），风险高于「只增列」
// 的常规迁移，必须独立、可审计。与 migrate_levelbinary.go 同一范式。
//
// ## 映射规则
//
// 按需求方选定口径：**降为「勾选的最高档」**——不丢权限，只收窄到一档。
//
//	15 → 8   （初级+中级+高级+最高 → 最高）
//	14 → 8   （中级+高级+最高     → 最高）
//	12 → 8   （高级+最高          → 最高）
//	 7 → 4   （初级+中级+高级     → 高级）
//	 3 → 2   （初级+中级          → 中级）
//	 1 → 1   （初级，不变）
//	 8 → 8   （最高，不变）
//
// ## 为什么用单条 CASE WHEN UPDATE
//
// 与 levelCompactSQL 同样的理由：分步 UPDATE 会二次命中（先 15→8，
// 后一步的 WHERE key_tiers=8 又会命中刚改完的行），正确性会被押在
// 执行顺序上。单条语句一次原子生效，且 rowsAffected 直接等于实际改动数。
//
// ## 幂等
//
// 收敛后每行的掩码都恰好一个 bit，再跑一遍时 CASE 全部落在
// 「ELSE key_tiers」分支 → 值不变。所以即便标记写入失败、下次启动重跑，
// 结果仍然正确（只是 rowsAffected 可能为 0）。
package app

// keyTierSingleMarkKey settings 键：密钥单档位收敛是否已完成
const keyTierSingleMarkKey = "key_tier_single_v1"

// keyTierSingleSQL 把多档位掩码收敛成「最高的那一位」
//
// 只处理 bit0-3 的组合。含 bit4（历史专享位）的行也在这里被归一：
// 专享是运行时由贡献者身份派生的，本就不该落库，收敛时一并清掉。
//
// ELSE key_tiers 而非 ELSE 1：已经是单档位的行保持原值，
// 否则每跑一次都会把所有人的档位打成初级。
const keyTierSingleSQL = `UPDATE client_keys SET key_tiers = CASE
  WHEN (key_tiers & 15) = 15 THEN 8
  WHEN (key_tiers & 15) = 14 THEN 8
  WHEN (key_tiers & 15) = 13 THEN 8
  WHEN (key_tiers & 15) = 12 THEN 8
  WHEN (key_tiers & 15) = 11 THEN 8
  WHEN (key_tiers & 15) = 10 THEN 8
  WHEN (key_tiers & 15) = 9  THEN 8
  WHEN (key_tiers & 15) = 7  THEN 4
  WHEN (key_tiers & 15) = 6  THEN 4
  WHEN (key_tiers & 15) = 5  THEN 4
  WHEN (key_tiers & 15) = 3  THEN 2
  WHEN (key_tiers & 15) = 0  THEN 1
  ELSE key_tiers
END
WHERE (key_tiers & 15) NOT IN (0, 1, 2, 4, 8)`

// MigrateKeyTierSingle 执行密钥单档位收敛（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响密钥数, 错误)。
//
// 调用点：启动时在 MigrateLevelBinary 之后。
//
// ## 为什么 (key_tiers & 15) = 0 也映射成 1
//
// 掩码 0 表示「这把密钥没有声明任何档位」。历史上有两种来源：
//   - 纯反代密钥（key_type=6，靠反代协议放行，不需要档位）
//   - 脏数据
//
// 前者改成 1（初级）是安全的：反代放行走的是 key_type=6 分支，
// 不看掩码；给它一个初级掩码只是让「万一它不是反代了」时仍能调最便宜的源。
// 后者本来就是脏数据，给初级是「宁可少给权限」的方向。
//
// ## 反代密钥会不会被改坏
//
// 不会。反代判定读的是 key_type=6（见 sources_part2.go 的
// SourceAllowedForRelay），与 key_tiers 无关。本迁移只动 key_tiers。
func (a *App) MigrateKeyTierSingle() (bool, int64, error) {
	// 已完成则直接返回（正常路径，每次启动走这里）
	if a.SettingGet(keyTierSingleMarkKey, "") == "1" {
		return false, 0, nil
	}

	// mydb.Pool.Exec 返回 (rowsAffected, lastInsertID, error)，affected 在前。
	// 原注释把顺序写反了，取值也随之写反：UPDATE 的 lastInsertID 恒为 0，
	// 于是迁移报告的行数永远是 0，无法判断「到底改了几行」。
	affected, _, err := a.DB.Exec(keyTierSingleSQL)
	if err != nil {
		// 失败即中止且不写标记：下次启动重试（语句本身幂等）
		return true, 0, err
	}

	// 数据改完才落标记
	if err := a.SettingPut(keyTierSingleMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
