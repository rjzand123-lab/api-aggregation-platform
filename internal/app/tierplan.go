// 档位月卡（user_tier_plans）：只授予档位，不带 token 量。
//
// ## 两条商业通道的分工（2026-12-05 需求方明确）
//
//	按量付费 + 档位月卡   扣 users.balance，跨档加价被月卡抵掉
//	额度包（Token Plan）  扣包内 token，不动余额，跨档加价本来就不生效
//
// 用户看到的是「两种买法」：
//
//	买档位月卡 → 按量付费不再被跨档加价（月卡到期自动恢复加价）
//	买额度包   → 按 token 量走包，与档位无关
//
// ## 为什么档位不进 users.level
//
// users.level 是标量，没有到期时间。写进去就是永久升级（`WHERE level < 1`
// 只升不降，见 productdeliver.go），用户买一次月卡就永远免费——
// 那样第二张月卡再也卖不出去。
//
// 本表每行自带 expire_at，过期后 TierPlanMask 返回 0，基准档位**当场**
// 回落到密钥自身勾选的档位（见 crosstier.go 的 ClientTierLevel）。
// 不需要任何降级任务，不存在「卡在中间」的状态。
//
// ## 缓存
//
// 与额度包同一套策略（L1 3s / Redis 5s / DB 为准），但**读法不同**：
// 额度包要整个 GrantSet（FIFO 扣量需要），本表只需要「有效行的档位并集」，
// 一个 int 就够。因此缓存里存 int，不存结构体。
package app

import (
	"encoding/json"
	"time"
)

// tierPlanCacheKey 档位月卡缓存键（Redis 与 L1 同名）
func tierPlanCacheKey(userID int) string { return "tierplan:user:" + Itoa(userID) }

// tierPlanL1TTL 进程内缓存时长
//
// 与额度包一致取 3 秒：买完月卡后最多 3 秒生效，用户无感；
// 而过期后最多 3 秒内还按旧档位算，代价可忽略（包本就按天计时）。
const tierPlanL1TTL = 3 * time.Second

// tierPlanRedisTTL Redis 缓存秒数
const tierPlanRedisTTL = 5

// TierPlanMask 该用户当前**有效**档位月卡开放的档位并集（无有效月卡返回 0）
//
// 「有效」= enabled=1 且 未过期。没有 token 用尽的概念——月卡是时间制。
//
// 返回 0 是正常路径（绝大多数用户没有月卡），调用方直接与其它掩码取并集即可。
func (a *App) TierPlanMask(userID int) int {
	if a == nil || userID <= 0 {
		return 0
	}
	key := tierPlanCacheKey(userID)
	// L1
	if a.l1 != nil {
		if v, ok := a.l1.get(key); ok {
			if n, ok := v.(int); ok {
				return n
			}
		}
	}
	// Redis
	if a.Redis != nil {
		if cached, err := a.Redis.Get(key); err == nil && cached != "" {
			var n int
			if json.Unmarshal([]byte(cached), &n) == nil {
				if a.l1 != nil {
					a.l1.set(key, n, tierPlanL1TTL)
				}
				return n
			}
		}
	}
	// DB 为准
	mask := a.tierPlanMaskFromDB(userID)
	if a.l1 != nil {
		a.l1.set(key, mask, tierPlanL1TTL)
	}
	if a.Redis != nil {
		if b, err := json.Marshal(mask); err == nil {
			a.Redis.SetEX(key, tierPlanRedisTTL, string(b))
		}
	}
	return mask
}

// tierPlanMaskFromDB 直接查库算有效档位并集
//
// 为什么并集而不是「取最新一张」：用户可能同时持有「高级月卡」与
// 「最高档月卡」（续费升级时的正常状态）。并集语义与额度包一致
// （见 usergrant/grantset.go 的 TierMask），两处口径必须相同。
//
// 过期判定交给 SQL 的 NOW()：用应用时间会与服务端时区不一致，
// 而 expire_at 是按站内时区写入的字符串时间。
func (a *App) tierPlanMaskFromDB(userID int) int {
	if a == nil || a.DB == nil {
		return 0
	}
	rows, err := a.DB.Query(
		"SELECT tier_mask FROM user_tier_plans "+
			"WHERE user_id = ? AND enabled = 1 AND (expire_at IS NULL OR expire_at > NOW())",
		userID)
	if err != nil {
		return 0
	}
	mask := 0
	for _, row := range rows {
		mask |= intOf(row, "tier_mask")
	}
	return mask
}

// TierPlanInvalidate 失效某用户的档位月卡缓存
//
// 发放/停用/删除月卡后**必须**调用，否则最多 5 秒内用户看到的还是旧档位
// （管理员点了「发卡」却提示「没有权限」，看起来像功能坏了）。
func (a *App) TierPlanInvalidate(userID int) {
	if a == nil || userID <= 0 {
		return
	}
	key := tierPlanCacheKey(userID)
	if a.l1 != nil {
		a.l1.del(key)
	}
	if a.Redis != nil {
		a.Redis.Del(key)
	}
}

// TierPlanAdd 给用户加一张档位月卡
//
// 纯 INSERT，绝不覆盖已有月卡——与额度包 AddBatch 同一套语义：
// 再买一张就是再续一段时间，旧卡的到期日不受影响。
func (a *App) TierPlanAdd(userID, tierMask int, expireAt, orderNo, remark string) error {
	if a == nil || a.DB == nil || userID <= 0 || tierMask == 0 {
		return nil
	}
	var exp any
	if expireAt != "" {
		exp = expireAt
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO user_tier_plans (user_id, tier_mask, expire_at, enabled, order_no, remark) "+
			"VALUES (?,?,?,1,?,?)",
		userID, tierMask&TierMaskUserEditable, exp, TruncRunes(orderNo, 64), TruncRunes(remark, 200))
	if err == nil {
		a.TierPlanInvalidate(userID)
	}
	return err
}

// TierPlanExpireAt 按天数算到期时间（0 = 永不过期，返回空串）
//
// 用 a.Now() 而不是 time.Now()：服务器时区与站点时区不一致时，
// 到期日会整体偏移一天，用户看到的「30 天」实际只有 29 天。
// 与 productdeliver.go 的 grantExpireAt 同一口径。
func (a *App) TierPlanExpireAt(days int) string {
	if days <= 0 {
		return ""
	}
	return a.Now().AddDate(0, 0, days).Format("2006-01-02 15:04:05")
}
