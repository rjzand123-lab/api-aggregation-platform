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

// AddUsedTier 按档位匹配 + FIFO 扣减（tier<0 表示不限档位）
//
// 与 AddUsed 的关系：AddUsed 是它的「不限档位」快捷方式，保留原签名
// 以免动到 20+ 处既有调用点；计费链路走本函数。
func (s *Store) AddUsedTier(userID int, tokens int64, tier int) error {
	if s.DB == nil || userID <= 0 || tokens <= 0 {
		return nil
	}
	now := s.now()
	gs := s.GetSet(userID)
	act := grantFilterByTier(gs.Active(now), tier)
	if len(act) == 0 {
		return nil
	}

	left := tokens
	for _, g := range act {
		if left <= 0 {
			break
		}
		take := left
		if g.TokenLimit > 0 {
			// 有限量：最多扣到本批上限，剩余的量给下一批
			rem := g.TokenLimit - g.TokenUsed
			if rem <= 0 {
				continue
			}
			if take > rem {
				take = rem
			}
		}
		if _, _, err := s.DB.Exec(
			"UPDATE user_extra_grant_batches SET token_used = token_used + ? WHERE id = ?",
			take, g.ID); err != nil {
			return err
		}
		left -= take
	}
	// 全部批次都已满（理论上不该走到这，因为 Actiive 已滤掉用尽的）：
	// 剩下的量没有归属，直接丢弃 —— 额度用尽后的调用由下一次请求拦截，
	// 本次已经发出去了无法取消，多记也没地方记。
	s.Invalidate(userID)
	return nil
}

// grantFilterByTier 过滤出「覆盖指定档位」的批次（tier<0 = 不过滤）
//
// 判据是 `TierMask & (1<<tier) != 0`：一份包声明自己开放哪些档位，
// 只有这次调用落在它开放的档位里，才该由它买单。
//
// ## 为什么不是「取最高档匹配」
//
// 有人会想「调高级就该扣开高级的那份包」，但一份包可能同时开
// bit0|bit1|bit2（历史数据与管理员手发都可能有）。按「包含该档」判定
// 天然支持这种多档包，且不需要额外定义「包的有效档位」。
//
// ## 为什么不过滤 kind（赠送 vs 付费）
//
// 赠送包与付费包在**计费上完全等价**（差别只在限速，见 grantset_tier.go）。
// 这里按档位匹配就够了；再加 kind 过滤会让「管理员发的赠送高级量包」
// 永远扣不到，等于白送。
func grantFilterByTier(list []*Grant, tier int) []*Grant {
	if tier < 0 {
		return list
	}
	bit := 1 << uint(tier)
	out := make([]*Grant, 0, len(list))
	for _, g := range list {
		if g != nil && g.TierMask&bit != 0 {
			out = append(out, g)
		}
	}
	return out
}

// SetUsedBatch 直接设置**指定批次**的已用量（人工校正）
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
