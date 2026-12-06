// 额度用量的写入与扣减（2026-12-05 从 store_part2.go 拆出）。
//
// ## 为什么单独成文件
//
// store_part2.go 原本管「批次的增删改」，加入「按档位匹配扣减」后
// 逼近 240 行死线。拆分依据是职责：那边管**配置**（改额度、改档位、
// 改到期），本文件管**用量**（token_used 的累加与清零）。
//
// 两者最容易混淆的地方是「都不改配置」：本文件里的所有操作都只动
// token_used 一列，绝不动 tier_mask / token_limit / expire_at ——
// 那正是「管理员改一下配置就白送一整份额度」这个漏洞的成因。
package usergrant

// ResetUsedBatch 清零**指定批次**的已用量（保留档位与总量 = 该批重新给满）
func (s *Store) ResetUsedBatch(userID, batchID int) error {
	if s.DB == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = 0 WHERE id = ? AND user_id = ?",
		batchID, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// ResetUsedAll 清零某用户**全部有效批次**的已用量
func (s *Store) ResetUsedAll(userID int) error {
	if s.DB == nil || userID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = 0 WHERE user_id = ?", userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// AddUsed 累加已用 token —— **按档位匹配 + FIFO 扣到各批次**
//
// 这是改造的核心：不能简单地对「某一份」加，必须按「先到期的先扣」分配。
//
// 为什么必须 FIFO：假设 A 批（3 天后到期）剩 100 万、B 批（30 天后到期）剩 0。
// 如果扣到 B 上，A 到期时那 100 万原封不动作废 = 白送；
// 如果扣到 A 上，A 的余量被真实消耗，到期作废的只是没花掉的部分。
//
// ## 2026-12-05 新增档位匹配（tier 参数）
//
// 旧实现只按 FIFO 扣，**不看这次调的是哪一档**。后果是免费的日额度
// （tier_mask=1，只开初级档）会被高级模型的调用吃掉：
//
//	免费用户买了高级量包、密钥勾了高级档 → 调高级模型
//	→ 日额度到期日最近，FIFO 排最前 → **先扣的是日额度**
//	→ 「每天 1000 万只能用于初级模型」这条要求被打破
//
// 现在的判据：**只扣「本档位被这份包覆盖」的批次**。
// 日额度只开 bit0，所以它只会被初级档（tier=0）的调用消耗。
//
// ## tier 传负数表示「不限档位」（旧行为）
//
// 保留给「不知道该按哪一档扣」的调用点（如人工校正、迁移脚本）。
// 生产计费链路必须传真实档位 —— 传负数等于关掉本保护。
//
// ## 一个刻意的副作用：跨档调用可能找不到匹配批次
//
// 用户只有 bit0 的日额度，却调了高级档（靠密钥勾选拿到的权限）。
// 此时没有任何批次覆盖 bit2 → 循环一次都不执行 → 本次调用**不扣任何包**。
// 这是正确行为：他不该用免费日额度为高级调用买单，而这种情况
// 在免费用户身上已被 BillingGate 拦住（无可用包 → 402），走不到这里。
func (s *Store) AddUsed(userID int, tokens int64) error {
	return s.AddUsedTier(userID, tokens, -1)
}


// SetUsedBatch 直接设置**指定批次**的已用量（人工校正）
//
// 正常消耗走 ConsumeTier 的 FIFO 原子认领；这个入口用于「把额度改成
// 已用尽」这种人工操作（UpdateBatch 刻意不覆盖 token_used）。
func (s *Store) SetUsedBatch(userID, batchID int, used int64) error {
	if s.DB == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	if used < 0 {
		used = 0
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = ? WHERE id = ? AND user_id = ?",
		used, batchID, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}
