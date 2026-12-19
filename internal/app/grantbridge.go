// 额外额度与 app 包的桥接层（多批次版，2026-11-25 改造）。
//
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"aiapigo/internal/app/usergrant"
	"aiapigo/internal/redisclient"
	"time"
)

// grantStore 构造额外额度存储（每次调用都新建，内部无状态，代价可忽略）
//
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func (a *App) UserGrant(userID int) *usergrant.Grant {
	return a.grantStore().Get(userID)
}

// UserExtraTierMask 某用户当前**有效**的额外档位掩码（各批并集）
//
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func (a *App) UserRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	// 2026-12-19：自用模式下付费门槛全开（无损切免费），不再看等级/额度
	if a.SelfUseModeOn() {
		return true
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
// 详细决策记录已移入知识库与提交说明。
func (a *App) EffectiveUserTierMaskFor(userID, _ int) int {
	// 2026-12-19：自用模式下付费门槛全开，所有人按全档位
	if a.SelfUseModeOn() {
		return 15
	}
	return UserAllowedTierMask(a.KeyTierLevelOf(userID)) |
		a.UserExtraTierMask(userID) | a.TierPlanMask(userID)
}

// KeyTierLevelOf 某用户可建密钥的最高档位序号（0..3）
//
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 grantbridge_part2.go ----

// 本文件由 grantbridge.go 按职责拆分而来（原文件超 200 行硬上限）。

// GrantPriceFactor 本次请求的最终价格系数
// 详细决策记录已移入知识库与提交说明。
func (a *App) GrantPriceFactor(c *Client, usedExtra bool) float64 {
	levelFactor := 1.0
	var g *usergrant.Grant
	if c != nil && c.UserID != nil && *c.UserID > 0 {
		if u := c.User; u != nil {
			levelFactor = usergrant.LevelFactor(intOf(u, "level"))
		}
		g = a.UserGrant(*c.UserID)
	}
	return usergrant.PriceFactor(levelFactor, g, usedExtra)
}

// GrantAddBatch 新增一份额度（追加，不影响已有批次）
func (a *App) GrantAddBatch(g *usergrant.Grant) error {
	return a.grantStore().AddBatch(g)
}

// GrantUpdateBatch 修改指定批次的配置（不改已用量）
func (a *App) GrantUpdateBatch(g *usergrant.Grant) error {
	return a.grantStore().UpdateBatch(g)
}

// GrantDeleteBatch 删除指定批次
func (a *App) GrantDeleteBatch(userID, batchID int) error {
	return a.grantStore().DeleteBatch(userID, batchID)
}

// GrantDelete 彻底收回该用户的**全部**额度
func (a *App) GrantDelete(userID int) error {
	return a.grantStore().DeleteAll(userID)
}

// GrantResetUsed 清零**全部批次**的已用量
func (a *App) GrantResetUsed(userID int) error {
	return a.grantStore().ResetUsedAll(userID)
}

// GrantResetUsedBatch 清零**指定批次**的已用量
func (a *App) GrantResetUsedBatch(userID, batchID int) error {
	return a.grantStore().ResetUsedBatch(userID, batchID)
}

// ---------------------------------------------------------------- 适配器

// l1Adapter 把 app.ttlCache 适配成 usergrant.L1
type l1Adapter struct{ c *ttlCache }

func (l l1Adapter) Get(key string) (any, bool) { return l.c.get(key) }
func (l l1Adapter) Set(key string, val any, ttl time.Duration) {
	l.c.set(key, val, ttl)
}
func (l l1Adapter) Del(key string) { l.c.del(key) }

// redisAdapter 把 redisclient.Pool 适配成 usergrant.Redis
//
// 注意 Del 的签名差异：Pool.Del 接受可变参数并返回 (int64, error)，
// 而接口只需要「删掉一个键」，因此这里吞掉返回值，只透传错误。
type redisAdapter struct{ c *redisclient.Pool }

func (r redisAdapter) Get(key string) (string, error) { return r.c.Get(key) }
func (r redisAdapter) SetEX(key string, sec int, v string) error {
	return r.c.SetEX(key, sec, v)
}
func (r redisAdapter) Del(key string) error {
	_, err := r.c.Del(key)
	return err
}
