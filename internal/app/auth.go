// 客户端密钥鉴权（Bearer / x-api-key）+ 三级缓存（L1 进程内 10s → Redis 15s → DB）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Client 认证后的客户端上下文
type Client struct {
	Key     map[string]any // client_keys 全字段
	User    map[string]any // 绑定用户；nil = 超级密钥
	KeyID   int
	UserID  *int
	KeyType *int
	// TierMask 密钥自身声明的档位掩码（client_keys.key_tiers 原值，**未经额度裁剪**）
	//
	// 注意：运行时选源**不要**直接用这个字段，用 EffectiveTierMask。
	// 保留原值是为了「额度耗尽后能自动回落」——库里不改数据，靠运行时裁剪。
	TierMask int
	// BillingMode 计费方式（client_keys.billing_mode，见 billmode.go）
	//
	//	0 自动：有包用包、包空了按开关决定   1 按量付费：固定余额   2 只用包
	//
	// 手动模式直接决定通道，自动模式才走 PickBillingChannel 的那几条规则。
	BillingMode int
	// AutoOrder 自动模式下三段的顺序（购买包 / 按量付费 / 每日免费额度）
	//
	// 默认 DefaultAutoOrder = 购买包 → 按量付费 → 每日免费额度；用户可自己调。
	// 见 billmode.go 的 AutoOrderOf / parseAutoOrder（脏值收敛成恰好三段）。
	AutoOrder []string
	// BaseTierMask 该用户**等级**允许的档位掩码（不含额外额度）
	//
	// 用于判定「本次调用是否超出原等级」：源档位落在 TierMask 内但不在
	// BaseTierMask 内 → 属于额外额度带来的权限，需要消耗 token 并按额度折扣计价。
	BaseTierMask int
	// ExtraTierMask 额外额度当前**有效**的档位掩码（停用/过期/用尽恒为 0）
	ExtraTierMask int
	// RelayAllowed 该密钥当前能否访问**反代源**
// 详细决策记录已移入知识库与提交说明。
	RelayAllowed bool
	// RelayOwned 反代权限是否**本来就属于该用户**（全权限=5 / 等级顶格）
	//
	// 与 RelayAllowed 的区别：RelayAllowed 还包含「额度临时授予」的情况。
	// 记账时必须用 RelayOwned 区分——本来就有权限的调用不该消耗额度，
	// 否则老用户调用反代会被无故扣掉一份赠送额度。
	RelayOwned bool
	// PlanTierMask 档位月卡当前开放的档位（0 = 没有月卡或已过期）
// 详细决策记录已移入知识库与提交说明。
	PlanTierMask int
	// EffectiveTierMask 运行时真正生效的掩码
// 详细决策记录已移入知识库与提交说明。
	EffectiveTierMask int
	// TierLocked 该密钥是否勾了「暂不使用资源包」
// 详细决策记录已移入知识库与提交说明。
	TierLocked bool
	// GrantExhaustStop 额度包用尽后是否「用完即停」（2026-12-05 方案 A）
// 详细决策记录已移入知识库与提交说明。
	GrantExhaustStop bool
}

// ExtractClientKey 取出请求里携带的客户端密钥明文
// 兼容 OpenAI（Authorization: Bearer）与 Anthropic（x-api-key）两种方式
// —— Claude Code 等官方客户端只发 x-api-key + anthropic-version。
func ExtractClientKey(authorization, xAPIKey string) string {
	auth := strings.TrimSpace(authorization)
	if auth == "" {
		return strings.TrimSpace(xAPIKey)
	}
	const bearer = "bearer "
	if len(auth) > len(bearer) && strings.EqualFold(auth[:len(bearer)], bearer) {
		return strings.TrimSpace(auth[len(bearer):])
	}
	// 不是 Bearer 形式时，仍回退到 x-api-key
	if k := strings.TrimSpace(xAPIKey); k != "" {
		return k
	}
	return ""
}

// HashKey 密钥明文 → 库中存储值
func HashKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return "h:" + hex.EncodeToString(sum[:])
}

// AuthBearer 验证密钥，返回客户端上下文；失败返回 nil
func (a *App) AuthBearer(plain string) *Client {
	if plain == "" {
		return nil
	}
	keyHash := HashKey(plain)
	l1Key := "auth:" + keyHash

	// L1
	if v, ok := a.l1.get(l1Key); ok {
		if _, isNeg := v.(negSentinel); isNeg {
			return nil
		}
		if m, ok := v.(map[string]any); ok {
			return a.resolveClient(m)
		}
	}
	// L2
	if cached, err := a.Redis.Get("auth:" + keyHash); err == nil {
		if cached == "null" {
			a.l1.setNeg(l1Key, 3*time.Second)
			return nil
		}
		var row map[string]any
		if json.Unmarshal([]byte(cached), &row) == nil {
			a.l1.set(l1Key, row, 10*time.Second)
			return a.resolveClient(row)
		}
	}
	// L3 DB
	row, err := a.DB.QueryRow("SELECT * FROM client_keys WHERE key_value = ? LIMIT 1", keyHash)
	if err != nil || intOf(row, "enabled") != 1 {
		a.authCacheNegative(l1Key)
		return nil
	}
	a.resolveUserInto(row)
	if len(row) == 0 {
		return nil // 绑定用户已失效 → 密钥失效
	}
	toCache := copyWithout(row, "user")
	if b, err := json.Marshal(toCache); err == nil {
		a.Redis.SetEX("auth:"+keyHash, 15, string(b))
	}
	a.l1.set(l1Key, toCache, 10*time.Second)
	return a.resolveClient(row)
}

// resolveClient 由缓存行恢复 Client（含 user 校验）
func (a *App) resolveClient(row map[string]any) *Client {
	m := copyMap(row)
	a.resolveUserInto(m)
	if len(m) == 0 {
		return nil
	}
	return a.buildClient(m)
}

// resolveUserInto 恢复 user 子对象：绑定用户则查库校验，用户被禁用/删除返回 nil
// （与 PHP auth_resolve_user 一致：密钥随用户一起失效）
func (a *App) resolveUserInto(row map[string]any) {
	if row == nil {
		return
	}
	uid := IntPtrOf(row, "user_id")
	if uid == nil {
		row["user"] = nil // 超级密钥
		return
	}
	// 走用户行缓存（见 usercache.go）：鉴权缓存命中时这里也命中，
	// 从而跳过「每个 /v1 请求一次 SELECT users」的往返（缺陷 #3）。
	user, err := a.UserByIDCached(*uid)
	if err != nil || user == nil {
		// 用户不存在/禁用 → 密钥失效
		for k := range row {
			delete(row, k)
		}
		return
	}
	row["user"] = user
}

// ---- 合并自 auth_part2.go ----

// 本文件由 auth.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：211 行（200 目标线之上，240 死线之下）。原因：buildClient 是单个 161 行函数（掩码合成 + 反代权限 + 额度回落全在一次计算里），authCacheNegative / UserByID / copyMap / copyWithout 是它和 auth.go 的配套小工具，各只有一两处调用。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。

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
