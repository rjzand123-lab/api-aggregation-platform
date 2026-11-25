// 额外额度与 app 包的桥接层。
//
// 为什么需要这一层：usergrant 包刻意不 import app（否则 app → usergrant →
// app 循环引用），它只依赖 mydb.Pool 与最小缓存接口。本文件负责把 App 的
// DB / L1 / Redis 注入进去，并对外提供 app 风格的便捷方法。
//
// 关联：
//   - internal/app/usergrant/grant.go   判定逻辑（并集、回落、价格系数）
//   - internal/app/usergrant/store.go   读写与缓存
//   - internal/app/auth.go              Client 挂载快照
//   - internal/httpsrv/userapi.go       建密钥时掩码并集
//   - internal/app/logging.go           BillingCharge 扣费系数与用量累加
package app

import (
	"aiapigo/internal/app/usergrant"
)

// grantStore 构造额外额度存储（每次调用都新建，内部无状态，代价可忽略）
//
// 不缓存 Store 实例：它只持有指针，重复构造不产生分配压力，
// 而缓存实例会在 App 的 DB/Redis 被替换（如测试注入）后指向旧对象。
func (a *App) grantStore() *usergrant.Store {
	return &usergrant.Store{
		DB:      a.DB,
		L1Cache: l1Adapter{a.l1},
		Redis:   redisAdapter{a.Redis},
		Now:     a.Now,
	}
}

// UserGrant 读取某用户的额外额度（无记录返回 nil）
func (a *App) UserGrant(userID int) *usergrant.Grant {
	g, err := a.grantStore().Get(userID)
	if err != nil {
		return nil
	}
	return g
}

// UserExtraTierMask 某用户当前**有效**的额外档位掩码
//
// 已停用/已过期/已用尽一律返回 0 —— 这是「自动回落」的对外唯一入口。
// 调用方拿到 0 就等于「该用户没有额外权限」，不需要自己再判一次状态，
// 避免各处漏判过期条件导致额度过期后仍能调用。
func (a *App) UserExtraTierMask(userID int) int {
	g := a.UserGrant(userID)
	if g == nil || !g.Enabled {
		return 0
	}
	if g.Expired(a.Now()) {
		return 0
	}
	if g.Exhausted() {
		return 0
	}
	return g.TierMask
}

// TierRelayBit 额外额度里「反代」这一项在掩码中的位
//
// 为什么用 bit4（值 16）而不是复用 TierRelay(4)：
// 档位掩码是「位」语义（bit n = 第 n 档），而 TierRelay=4 是「档位值」。
// 若把 4 直接当位用会与「bit2=高级档」冲突，因此反代在掩码里取 bit4=16，
// 与四个模型档位（bit0-3）互不干扰。
const TierRelayBit = 1 << 4 // 16

// GrantMaskAll 额外额度允许勾选的全部位（bit0-3 四档 + bit4 反代）
const GrantMaskAll = 0x0F | TierRelayBit // 31

// UserExtraRelayAllowed 该用户是否持有「有效且未用尽」的额外反代额度
//
// 与 UserExtraTierMask 同一套回落语义：停用/过期/用尽任一成立即返回 false。
func (a *App) UserExtraRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	g := a.UserGrant(userID)
	if g == nil || !g.Enabled {
		return false
	}
	if g.Expired(a.Now()) || g.Exhausted() {
		return false
	}
	return g.TierMask&TierRelayBit != 0
}

// UserRelayAllowed 该用户当前能否使用反代渠道（等级 >= 4 或持有有效反代额度）
//
// 这是 httpsrv 层判断「能不能建反代密钥」的唯一口径，替代原先散落的
// `level < 4` 硬编码——否则额度授予的反代权限在建密钥环节会被拦下。
func (a *App) UserRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	if u, err := a.UserByID(userID); err == nil && u != nil {
		if intOf(u, "level") >= 4 {
			return true
		}
	}
	return a.UserExtraRelayAllowed(userID)
}

// EffectiveUserTierMaskFor 某用户等级 + 额外额度合并后的档位掩码
//
// 这是建密钥/改密钥时「允许勾选哪些档位」的唯一口径：
//
//	原等级掩码 | 有效额外档位
//
// 只做并集、绝不缩小：即使额外额度配置有误（如给了比原等级更低的档），
// 也不会把用户原有权限收走。
//
// 为什么不复用 UserAllowedTierMask：那个是「纯等级」口径，语义上不该被
// 额外额度污染（超级密钥、后台建密钥等场景仍需要纯等级值）。
func (a *App) EffectiveUserTierMaskFor(userID, level int) int {
	return UserAllowedTierMask(level) | a.UserExtraTierMask(userID)
}

// GrantConsume 记录一次「使用了额外额度」的 token 消耗
//
// 只累加用量，不判断是否超额 —— 超额由下一次请求的 EffectiveTierMask 拦截。
// 这样做的原因：本次请求已经成功发出去了，无法「取消」，只能记账；
// 让超额在下次请求时生效，才不会出现「用户正在用的流式响应被中途打断」。
func (a *App) GrantConsume(userID int, tokens int64) {
	if userID <= 0 || tokens <= 0 {
		return
	}
	// 只有确实存在额度记录时才写库，避免给没有额度的用户白跑一次 UPDATE
	if g := a.UserGrant(userID); g == nil {
		return
	}
	_ = a.grantStore().AddUsed(userID, tokens)
}

// UsedExtraTier 本次调用是否「用到了额外额度」
//
// 判定依据是**最终实际使用的源**的档位，而不是请求里写的模型名：
//
//	源 tier 落在 BaseTierMask（原等级）内        → 没用到额外额度
//	源 tier 超出 BaseTierMask 但在 TierMask 内   → 用到了额外额度
//
// 为什么必须看实际源：同一模型名可能同时存在于多个档位的源上（family 模式），
// 只看模型名无法判断这次到底花的是哪一档的配额。看实际源则精确到「这次
// 真的调了高级档的上游」，计价与记账才对得上。
//
// 反代源（tier=4 或反代协议）不参与档位折扣：它走的是另一套权限体系
// （密钥类型而非档位掩码），硬套档位会得出错误结论。
func (a *App) UsedExtraTier(c *Client, sourceID int) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	// 用户没有额外额度时，任何调用都不可能是「用额外额度」
	if c.ExtraTierMask == 0 {
		return false
	}
	if sourceID <= 0 {
		return false
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return false
	}
	if IsRelaySource(src) || intOf(src, "tier") == TierRelay {
		// 反代源：本次是否「靠额度才被允许」
		//
		// 判据：密钥本身不是反代类型、用户等级也不够，那就只可能是额度
		// 授予的权限 → 本次消耗额度。反过来，本来就有反代权限的用户
		// （level>=4 或 key_type=6）走反代不该被扣额度，否则等于惩罚老用户。
		//
		// 之前这里直接 return false，导致反代调用完全不扣 token，
		// 额度永远用不尽 → 永远不会回落 → 等于永久白送反代权限。
		return c.RelayAllowed && !c.RelayOwned
	}
	tier := intOf(src, "tier")
	// 用「额度解锁位」而不是密钥声明的 TierMask 判定（2026-11-24 修）：
	//
	// 原实现传 c.TierMask（密钥 key_tiers 原值），当密钥勾的档位超出用户
	// 原等级时，即使额度已用尽（EffectiveTierMask 已裁掉该位），
	// 这里仍会因为 TierMask 含该位而误判「用到了额度」→ 继续扣额度、
	// 继续给折扣，形成「额度用完了还在花」的错误。
	// ExtraOnlyTierMask = EffectiveTierMask &^ BaseTierMask 已经含回落语义。
	return usergrant.GrantsExtraTier(c.BaseTierMask, c.ExtraOnlyTierMask()|c.BaseTierMask, tier)
}
