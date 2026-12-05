// 本文件由 auth.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"time"
)

// buildClient 组装认证上下文（方法形式：需要读用户的额外额度）
func (a *App) buildClient(row map[string]any) *Client {
	if len(row) == 0 {
		return nil
	}
	c := &Client{Key: row, KeyID: intOf(row, "id")}
	c.UserID = intPtrOf(row, "user_id")
	if u, ok := row["user"].(map[string]any); ok {
		c.User = u
	}
	c.KeyType = intPtrOf(row, "key_type")
	c.TierMask = KeyTierMask(row)
	// 额外额度：base（等级）与 extra（额度）分开存，运行时掩码按并集裁剪。
	// 超级密钥（无绑定用户）没有任何额度概念，直接全权。
	if c.UserID == nil {
		c.BaseTierMask = 15
		c.ExtraTierMask = 0
		c.EffectiveTierMask = c.TierMask
		// 超级密钥（无绑定用户）天然全权限
		c.RelayAllowed = true
		c.RelayOwned = true
		return c
	}
	base := UserAllowedTierMask(intOf(c.User, "level"))
	c.BaseTierMask = base
	c.ExtraTierMask = a.UserExtraTierMask(*c.UserID)
	// 档位月卡（2026-12-05）：与额度包**分开**取，不并进 ExtraTierMask。
	// 理由见 auth.go 的 PlanTierMask 注释：并进去会让 ExtraOnlyTierMask
	// 把月卡带来的档位误判成「消耗额度包」。
	c.PlanTierMask = a.TierPlanMask(*c.UserID)
	c.TierLocked = keyTierLocked(row)

	// 运行时生效掩码（**2026-12-04 最终口径：包可以临时解锁高级渠道**）
	//
	// ## 现行规则
	//
	//	生效掩码 = 密钥勾选的档位 | 额度包开放的档位
	//
	// 两条**同时满足**才生效（并集之后仍要过密钥勾选这一关）：
	//
	//	密钥没勾 bit3  → 就算有高级量包也调不到高级渠道
	//	密钥勾了 bit3  → 有高级量包时才真的能用，包用完/到期自动失效
	//
	// 这个「与」关系是关键：它让「高级量包」既能临时解锁渠道，
	// 又不会绕过用户自己的密钥设置。
	//
	// ## 为什么又允许额度包授予档位（需求方 2026-12-04 晚些时候改口）
	//
	// 需求原话：「让他自己选择加量免费的，还是直接相当于是买高级的」。
	//
	// 即商品层要出现两种加量包：
	//
	//	免费量包（tier_mask=0）→ 只加量，只能用免费渠道
	//	高级量包（tier_mask=8）→ 加量 + **临时**解锁高级渠道
	//
	// 「临时」正是额度包天然具备的语义：包用完或到期，
	// UserExtraTierMask 自动变 0（见 grantbridge.go 的 Active 复用），
	// 权限随之回落。不需要额外的「降级」逻辑。
	//
	// ## 与上一版（同日更早）的区别
	//
	// 上一版是「额度包一律不给档位」，理由是防止 9.9 元体验包
	// 撬掉 159 元重度月卡。那个顾虑现在靠**商品定价**解决，
	// 而不是靠剥夺机制：高级量包定价显著高于免费量包
	// （见商品表：同额度下 Pro 版约 2.5 倍价）。
	//
	// 换句话说：**把「高级渠道」当商品卖，而不是当特权藏起来。**
	// 用户看得见差价、算得清值不值，这比「买包也用不了」的
	// 隐性限制更容易被接受。
	//
	// ## TierLocked 仍然有效
	//
	// 用户主动锁定 = 「先别动我的包」，此时按纯密钥勾选走。
	// 这既是权限语义（锁住档位），也是计费语义（走余额通道，
	// 见 billingchannel.go 的第 ② 条）——两处口径一致。
	// 月卡在锁定状态下**也叠加**：锁定的语义是「先别动我的额度包」，
	// 不是「别用我花钱买的月卡」。见 auth.go 的 TierLocked 注释。
	if c.TierLocked {
		c.EffectiveTierMask = c.TierMask | c.PlanTierMask
	} else {
		c.EffectiveTierMask = c.TierMask | c.ExtraTierMask | c.PlanTierMask
	}

	// 纯反代密钥（key_type=6 且未勾任何公共档位）必须补上 bit3（最高档）。
	//
	// 为什么必须补：反代渠道的访问判定是 KeyMaskAllowsTier(mask, TierRelay)，
	// 而 TierEffective 把 tier=4 折成 3 → 实际判 bit3。纯反代密钥的
	// key_tiers 是 0（「纯反代」在库里就是这么存的，见 resolveKeyCreatePerms），
	// 若不补位，掩码里没有 bit3 → 连自己该走的反代源都进不去。
	//
	// 旧公式下这个问题被掩盖了：base | extra | 0 对最高等级用户等于 15，
	// 顺手带上了 bit3；而等级不再授予档位后，0 就是真的 0，必须显式补。
	//
	// 语义上也成立：「最高 = 反代」（TierEffective），所以一把纯反代密钥
	// 就是「一把只勾了最高档的密钥」，两者不该有权限差异。
	if c.TierMask == 0 && c.KeyType != nil && *c.KeyType == KEYTypeRelay {
		c.EffectiveTierMask |= 1 << 3
	}
	// 专享（2026-11-27）：贡献者身份自动叠加，用户不可手动勾选/取消。
	//
	// 语义是「这条通道属于我」——能调用自己贡献的上游账号。它由
	// users.is_contributor 派生（见 keyowner.go 的 source_key_owners），
	// 因此**不写进 key_tiers**：贡献解除时无需回头清理每把密钥，
	// 下次请求自然消失。锁定档位时也照样叠加——锁的是「别动我的额度包」，
	// 不是「别用我自己贡献的账号」。
	if intOf(c.User, "is_contributor") == 1 {
		c.EffectiveTierMask |= TierExclusiveBit
	}

	// 反代权限：密钥类型 / 等级 / 额外额度三者任一成立
	isRelayKey := c.KeyType != nil && *c.KeyType == KEYTypeRelay
	// 全权限密钥(5) 在 SourceAllowedForRelay 里本来就放行反代源，这里一并算上，
	// 让 RelayAllowed 成为「是否可访问反代源」的唯一口径，避免两处判断不一致
	fullPerm := c.KeyType != nil && *c.KeyType == 5
	levelOK := intOf(c.User, "level") >= LevelMax
	c.RelayOwned = isRelayKey || fullPerm || levelOK
	c.RelayAllowed = c.RelayOwned || a.UserExtraRelayAllowed(*c.UserID)
	// 超级密钥语义（key_type=NULL 即全权限）在 KeyTierMask 里已返回 15，
	// 与 base|extra 相与不会缩水；此处无需特判。
	return c
}

// authCacheNegative 缓存无效密钥，防暴力枚举反复查库
// 注意 Redis 键必须与读取键一致（PHP 侧曾有 'auth:auth:xxx' 错位 bug）
func (a *App) authCacheNegative(l1Key string) {
	a.l1.setNeg(l1Key, 3*time.Second)
	// l1Key 形如 "auth:<hash>"，与 L2 读取键同名，必须一致（PHP 曾有 auth:auth: 错位 bug）
	a.Redis.SetEX(l1Key, 5, "null")
}

// UserByID 查用户（仅启用中的）
func (a *App) UserByID(id int) (map[string]any, error) {
	row, err := a.DB.QueryRow("SELECT * FROM users WHERE id = ? AND enabled = 1 LIMIT 1", id)
	if err != nil {
		return nil, err
	}
	return row, nil
}

func copyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyWithout(m map[string]any, skip string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k == skip {
			continue
		}
		out[k] = v
	}
	return out
}
