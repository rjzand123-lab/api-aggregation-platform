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
	// 密钥档位是否「显式锁定」（2026-11-26 修正）
	//
	// 历史问题：`key_tiers` 同时承担两种语义，代码却当成一种——
	//
	//	A. 默认值：建密钥时用户权限就是免费档，存了 1，用户并未主动限制
	//	B. 主动限制：用户有高级额度，自己只想让这把密钥用免费档
	//
	// 旧实现一律 `key_tiers & (base|extra)`，把 A 也当硬限制。后果是
	// **管理员发额度后，所有已存在的密钥立即失效**（它们建的时候还没有那个
	// 档位），管理员想不到要回去逐把改密钥，额度永远消耗不掉——实测就是
	// 「免费用户送了高级额度，额度一分没动」。
	//
	// 现在按 tier_locked 区分：
	//   tier_locked=1 → 严格按 key_tiers（B，保留自我限制能力）
	//   tier_locked=0 → 跟随用户等级+额度（A，额度一发即生效）
	//
	// 反代密钥（key_type=6）不参与模型档位，保持原样传 0。
	if keyTierLocked(row) {
		c.EffectiveTierMask = c.TierMask & (base | c.ExtraTierMask)
	} else {
		// 未锁定：等级基础档 ∪ 额度档 ∪ **密钥自身声明的档位**（2026-11-27）。
		//
		// 为什么把密钥声明的档位也算进来：新的收费口径不再用「权限」拦高档位，
		// 而是「想用买不起的东西就多花钱」——超出等级的档位由跨档倍率
		// （crosstier.go 的 CrossTierFactor，1.3/1.6/2.0）在计费时加价。
		// 若这里仍把超标档裁掉，倍率永远触发不到，也就退化成「必须先买额度」，
		// 与需求不符。
		//
		// 余额不足仍由 billing_enforce 在计费处拦截，不存在「白用」。
		c.EffectiveTierMask = base | c.ExtraTierMask | c.TierMask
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
