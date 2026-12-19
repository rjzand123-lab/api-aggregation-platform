// 本文件由 auth.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：211 行（200 目标线之上，240 死线之下）。原因：buildClient 是单个 161 行函数（掩码合成 + 反代权限 + 额度回落全在一次计算里），authCacheNegative / UserByID / copyMap / copyWithout 是它和 auth.go 的配套小工具，各只有一两处调用。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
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
	c.UserID = IntPtrOf(row, "user_id")
	if u, ok := row["user"].(map[string]any); ok {
		c.User = u
	}
	c.KeyType = IntPtrOf(row, "key_type")
	c.TierMask = KeyTierMask(row)
	c.BillingMode = BillingModeOf(row)
	c.AutoOrder = AutoOrderOf(row)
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
	// 2026-12-08：档位上限改由 users.key_tier_level 决定（等级已恒定为一，
	// 读 level 会让所有人拿到全档位、跨档加价恒为 ×1.0）。
	base := UserAllowedTierMask(a.KeyTierLevelOf(*c.UserID))
	c.BaseTierMask = base
	c.ExtraTierMask = a.UserExtraTierMask(*c.UserID)
	// 档位月卡（2026-12-05）：与额度包**分开**取，不并进 ExtraTierMask。
	// 理由见 auth.go 的 PlanTierMask 注释：并进去会让 ExtraOnlyTierMask
	// 把月卡带来的档位误判成「消耗额度包」。
	c.PlanTierMask = a.TierPlanMask(*c.UserID)
	c.TierLocked = keyTierLocked(row)
	// 额度包用尽后的行为：默认 stop（用完即停），见 auth.go 的 GrantExhaustStop。
	//
	// 用 == 0 判定「停」而不是 == 1 判定「扣钱」：列缺失/脏数据时 intOf 返回 0
	// → 判成停 → 不扣钱。方向偏保守，见字段注释。
	c.GrantExhaustStop = intOf(row, "grant_exhaust_action") == 0

	// 运行时生效掩码（**2026-12-04 最终口径：包可以临时解锁高级渠道**）
	//
	// 详细决策记录已移入知识库与提交说明。
	if c.TierLocked {
		c.EffectiveTierMask = c.TierMask | c.PlanTierMask
	} else {
		c.EffectiveTierMask = c.TierMask | c.ExtraTierMask | c.PlanTierMask
	}

	// 只有「这一笔真的用额度包付账」时才锁到初级档（2026-12-05 方案 A，
	// 2026-12-08 通道修正）。
	// 详细决策记录已移入知识库与提交说明。
	if a.UserGrantSet(*c.UserID).OnlyFreeTier(a.Now()) {
		c.EffectiveTierMask = narrowToPrimaryTier(c.EffectiveTierMask, c.PlanTierMask, a.PickBillingChannel(c))
	}

	// 专享（2026-11-27）：贡献者身份自动叠加，用户不可手动勾选/取消。
	//
	// 详细决策记录已移入知识库与提交说明。
	if intOf(c.User, "is_contributor") == 1 {
		c.EffectiveTierMask |= TierExclusiveBit
	}

	// 反代权限：全权限密钥 / 等级顶格 任一成立（2026-12-12 去掉 key_type=6）
	fullPerm := c.KeyType != nil && *c.KeyType == 5
	levelOK := intOf(c.User, "level") >= LevelMax || a.SelfUseModeOn()
	c.RelayOwned = fullPerm || levelOK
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
	// 带上 API 暂停状态（2026-12-09）：内容安全命中后不再封账号，只停 API。
	// 用 LEFT JOIN 而不是再查一次表：鉴权是每个 /v1 请求的热路径，
	// 多一次往返等于把并发砍半；user 行本来就有 5s 缓存，随缓存一起生效。
	row, err := a.DB.QueryRow(
		`SELECT u.*,
		        (b.user_id IS NOT NULL) AS api_banned,
		        COALESCE(b.reason, '') AS api_ban_reason,
		        COALESCE(b.moderation_ref, '') AS api_ban_ref
		   FROM users u
		   LEFT JOIN api_bans b ON b.user_id = u.id AND b.lifted_at IS NULL
		  WHERE u.id = ? AND u.enabled = 1 LIMIT 1`, id)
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
