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
	c.TierLocked = keyTierLocked(row)

	// 运行时生效掩码（**2026-11-27 口径修正，需求方明确**）
	//
	// 需求原话：「除非是有资源包的情况，否则勾选什么就是什么」+
	// 「假如说有额度包了，但是我不想先使用额度包的，那么就需要打开这个功能」。
	//
	// 于是权限只有一个来源：**密钥勾选的档位**。等级（base）只决定跨档倍率
	// （见 crosstier.go：跨 1 档 ×1.3 / 2 档 ×1.6 / 3 档 ×2.0），不再授予档位。
	//
	//	未锁定（默认）→ TierMask | ExtraTierMask   勾选 + 资源包叠加
	//	已锁定        → TierMask                    只用勾选，资源包先不动
	//
	// 旧实现是 `base | ExtraTierMask | TierMask`，把等级全档位也并了进来。
	// 而 UserAllowedTierMask(3)=15（最高等级=全档位），结果就是
	// **最高等级用户勾什么都等于全档位**：密钥弹窗里勾「最高+高级」，
	// 运行时照样能走初级源，且 family 模式取最小档 → 实际一直落在初级源上。
	// 这就是「设了高级却总走初级」的真正根因，与密钥独占无关。
	//
	// 为什么等级不能继续授予档位：等级若自带全档位，「勾选」就永远无法收窄，
	// 密钥弹窗里那个多选框就是装饰品；而用户真正需要表达的是
	// 「这把密钥只走这几档」，等级表达的是「我最多愿意付多少加价」，两者正交。
	//
	// 反代密钥（key_type=6）不参与模型档位，保持原样传 0。
	if c.TierLocked {
		c.EffectiveTierMask = c.TierMask
	} else {
		c.EffectiveTierMask = c.TierMask | c.ExtraTierMask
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
