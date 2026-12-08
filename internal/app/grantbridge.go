// 额外额度与 app 包的桥接层（多批次版，2026-11-25 改造）。
//
// 为什么需要这一层：usergrant 包刻意不 import app（否则 app → usergrant →
// app 循环引用），它只依赖 mydb.Pool 与最小缓存接口。本文件负责把 App 的
// DB / L1 / Redis 注入进去，并对外提供 app 风格的便捷方法。
//
// 改造要点：一个用户可以有**多份**额度（每份独立到期）。
// 所有「该用户能用什么、还剩多少」的判断都收敛到 UserGrantSet 上，
// 单份的 UserGrant 保留为「有效批次的聚合视图」，让既有调用点零改动。
//
// 关联：
//   - internal/app/usergrant/grant.go      单份判定（过期、用尽、折扣）
//   - internal/app/usergrant/grantset.go   多份集合（并集、FIFO、聚合）
//   - internal/app/usergrant/store.go      读写与缓存
//   - internal/app/auth.go                 Client 挂载快照
//   - internal/httpsrv/userapi.go          建密钥时掩码并集
//   - internal/app/logging.go              BillingCharge 扣费系数与用量累加
package app

import (
	"aiapigo/internal/app/usergrant"
)

// grantStore 构造额外额度存储（每次调用都新建，内部无状态，代价可忽略）
//
// 不缓存 Store 实例：它只持有指针，重复构造不产生分配压力，
// 而缓存实例会在 App 的 DB/Redis 被替换（如测试注入）后指向旧对象。
//
// **为什么 nil 时传 nil 接口而不是包一层适配器**（2026-12-03 修）：
// redisAdapter{a.Redis} 是一个**非 nil 的接口值**，即使 a.Redis 为 nil，
// Store 里 `if s.Redis != nil` 也会判真，然后调用 nil *Pool 的方法 → panic。
//
// 以前这条路径只在「用户有额度」时才被走到，影响面小；现在限速判定
// （rpmtier.go）**每个请求**都要读额度集合，Redis 未就绪就会让全站 500。
// 语义上也该如此：Store 的 nil 判断本来就是为「缓存不可用则退化为查库」准备的。
func (a *App) grantStore() *usergrant.Store {
	s := &usergrant.Store{DB: a.DB, Now: a.Now}
	if a.l1 != nil {
		s.L1Cache = l1Adapter{a.l1}
	}
	if a.Redis != nil {
		s.Redis = redisAdapter{a.Redis}
	}
	return s
}

// UserGrantSet 读取某用户的**全部**额度批次（含已失效的）
//
// 返回的集合永远非 nil（无额度时是空集合），调用方不必判 nil。
// 要看「当前有效哪些档、还剩多少」用集合上的 TierMask/RemainingTokens。
func (a *App) UserGrantSet(userID int) *usergrant.GrantSet {
	return a.grantStore().GetSet(userID)
}

// UserGrant 读取某用户的**有效额度聚合视图**（无有效额度返回 nil）
//
// 语义与改造前完全一致（改造前：无记录 → nil），因此既有 20+ 处调用点
// 不需要任何修改就能继续工作。聚合口径：
//
//	TokenLimit  各有效批次上限之和（任一不限量 → 0 = 不限量）
//	TokenUsed   各有效批次已用之和
//	TierMask    各有效批次档位并集
//	ExpireAt    最晚到期时间（空 = 永不过期）
//	DeductMode  最优惠的扣费模式
//
// 注意：返回的是**只读聚合**，不要拿它去 Save/UpdateBatch（会写出假批次）。
func (a *App) UserGrant(userID int) *usergrant.Grant {
	return a.grantStore().Get(userID)
}

// UserExtraTierMask 某用户当前**有效**的额外档位掩码（各批并集）
//
// 已停用/已过期/已用尽一律返回 0 —— 这是「自动回落」的对外唯一入口。
// 调用方拿到 0 就等于「该用户没有额外权限」，不需要自己再判一次状态，
// 避免各处漏判过期条件导致额度过期后仍能调用。
//
// 多批次语义：**任一**批次有效就贡献它的档位（并集），
// 不是「全部有效才算」—— 旧批到期不该让新批的权限一起消失。
func (a *App) UserExtraTierMask(userID int) int {
	if userID <= 0 {
		return 0
	}
	return a.UserGrantSet(userID).TierMask(a.Now())
}

// GrantMaskAll 额外额度允许勾选的全部位（bit0-3 四档，其中 bit3 = 最高/反代）
//
// **不再包含 bit4**：bit4 是专享，只能由贡献者身份派生。
// 允许管理员在这里发 bit4 等于手工给某人发「专享」，与
// 「专享是给他们贡献的，而且是自动绑定」的口径冲突。
const GrantMaskAll = TierMaskUserEditable // 15

// UserExtraRelayAllowed 该用户是否持有「有效且未用尽」的额外反代额度
//
// 与 UserExtraTierMask 同一套回落语义：停用/过期/用尽任一成立即不算。
// 多批次：任一批次带 bit4 且有效即放行。
func (a *App) UserExtraRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	return a.UserGrantSet(userID).HasRelay(a.Now())
}

// UserRelayAllowed 该用户当前能否使用反代渠道（等级达最高 或 持有有效反代额度）
//
// 这是 httpsrv 层判断「能不能建反代密钥」的唯一口径，替代原先散落的
// `level < 4` 硬编码——否则额度授予的反代权限在建密钥环节会被拦下。
//
// 2026-11-27 等级压缩后：门槛从 `level >= 4`（原「特权」）改为
// `level >= LevelMax`（=3「最高」）。原 level=4 的历史数据已由
// migrate_levels.go 迁移到 level=3，语义等价。
func (a *App) UserRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	if u, err := a.UserByID(userID); err == nil && u != nil {
		if intOf(u, "level") >= LevelMax {
			return true
		}
	}
	return a.UserExtraRelayAllowed(userID)
}

// EffectiveUserTierMaskFor 某用户等级 + 额外额度合并后的档位掩码
//
// 这是建密钥/改密钥时「允许勾选哪些档位」的唯一口径：
//
//	原等级掩码 | 有效额外档位（各批并集）
//
// 只做并集、绝不缩小：即使额外额度配置有误（如给了比原等级更低的档），
// 也不会把用户原有权限收走。
//
// 为什么不复用 UserAllowedTierMask：那个是「纯等级」口径，语义上不该被
// 额外额度污染（超级密钥、后台建密钥等场景仍需要纯等级值）。
// 2026-12-05：并上档位月卡（PlanTierMask）。
//
// 不加这一项会出现「买了月卡却建不了高档位密钥」：建密钥的上限由本函数
// 决定（见 httpsrv/userapi_keyperms.go），月卡档位不在里面就被裁掉，
// 用户付了钱却发现密钥勾不上最高档——比不给权限更糟，因为收过钱了。
// ## 2026-12-08：第二个参数不再使用
//
// 它原本是 users.level（免费/付费两级）。等级恒定为一后，档位上限改由
// users.key_tier_level 决定（见 levels.go 的 UserAllowedTierMask 说明）。
// 参数保留在签名里只为不牵动 4 个调用点（建密钥 / 改档位 / 用户信息 / 额度页）。
func (a *App) EffectiveUserTierMaskFor(userID, _ int) int {
	return UserAllowedTierMask(a.KeyTierLevelOf(userID)) |
		a.UserExtraTierMask(userID) | a.TierPlanMask(userID)
}

// KeyTierLevelOf 某用户可建密钥的最高档位序号（0..3）
//
// 读 users.key_tier_level（见 migrate_usertier.go）。这是**跨档加价的基准**：
// 用户能建的最高档密钥 = 他调用时不被加价的上限。
//
// ## 为什么查库而不是走 Client 快照
//
// 调用方有两类：① 鉴权链路（buildClient，每请求一次，本来就要读 users 行）；
// ② 后台/用户端展示（低频）。两类都不在热路径的循环里，直接查一次最简单，
// 且不会因为 Client 缓存过期而让「刚放开档位」延迟生效。
//
// 失败一律返回 0（初级）：方向是「多收跨档费」，不会悄悄给出折扣。
func (a *App) KeyTierLevelOf(userID int) int {
	if a == nil || a.DB == nil || userID <= 0 {
		return 0
	}
	row, err := a.DB.QueryRow("SELECT key_tier_level FROM users WHERE id = ? LIMIT 1", userID)
	if err != nil || row == nil {
		return 0
	}
	tier := intOf(row, "key_tier_level")
	if tier < 0 || tier > TierMax {
		return 0
	}
	return tier
}
