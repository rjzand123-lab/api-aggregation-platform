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
	// 与：密钥自身声明范围 ∩ 用户实际可用范围
	//
	// 用「与」而不是「直接等于 effective」，是因为密钥可能只勾了「免费档」，
	// 而用户有高级档额外额度——此时这把密钥仍应只调免费档，不能因为
	// 用户名下有额度就把所有密钥一并提权。
	c.EffectiveTierMask = c.TierMask & (base | c.ExtraTierMask)

	// 反代权限：密钥类型 / 等级 / 额外额度三者任一成立
	isRelayKey := c.KeyType != nil && *c.KeyType == KEYTypeRelay
	// 全权限密钥(5) 在 SourceAllowedForRelay 里本来就放行反代源，这里一并算上，
	// 让 RelayAllowed 成为「是否可访问反代源」的唯一口径，避免两处判断不一致
	fullPerm := c.KeyType != nil && *c.KeyType == 5
	levelOK := intOf(c.User, "level") >= 4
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
