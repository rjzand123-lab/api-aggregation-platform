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
	// 只有「这一笔真的用额度包付账」时才锁到初级档（2026-12-05 方案 A，
	// 2026-12-08 通道修正）。
	//
	// 需求原话（2026-12-05）：「只有没有付费的额度包，那么优先用初级模型额度包。」
	// 需求原话（2026-12-08）：「我们本身就是两个体系，按量付费和 Plan 包。
	// 你如果按量付费，不能跨档调用，那有什么用呢」。
	//
	// 规则：
	//
	//	手上有 paid 包（买过额度包/月卡）        → 不限制，按密钥勾选照常走
	//	只有初级档资源 + 这一笔走 Token Plan    → 锁到初级档（恰好 =1）
	//	只有初级档资源 + 这一笔走余额（按量付费）→ **不锁**，按密钥勾选走
	//
	// 为什么要看通道：跨档调用正是按量付费的卖点（倍率见 crosstier.go）。
	// 只看「有没有付费包」会把按量付费的密钥一起按死 —— 用户已经开了
	// 「用完继续扣余额」、余额里也有钱，却因为当天领了一份免费日额度被压进
	// 初级档，连高级/最高档的源都进不去，报错还写成「模型不存在」
	// （2026-12-08 实测：管理员那把最高档密钥就这么废了一整天）。
	//
	// 为什么锁到「恰好初级」而不是与 1 相与：没勾 bit0 的密钥（例如只勾了
	// 最高）相与会得到 0 档 —— 一个模型都调不到，与「免费用户仍可调初级」
	// 的规则相反。判定收在 narrowToPrimaryTier（billingchannel.go），可单测。
	//
	// 月卡（PlanTierMask）是买来的，必然伴随 paid 语义，所以它也在判据里。
	if a.UserGrantSet(*c.UserID).OnlyFreeTier(a.Now()) {
		c.EffectiveTierMask = narrowToPrimaryTier(c.EffectiveTierMask, c.PlanTierMask, a.PickBillingChannel(c))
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
