// 客户端密钥鉴权（Bearer / x-api-key）+ 三级缓存（L1 进程内 10s → Redis 15s → DB）。
//
// 严格对齐 PHP 的 common/auth.php auth_bearer() 与 common/auth-cache.php：
//   - 密钥以 key_value 列存 "h:"+sha256(明文)，比较用哈希而非明文
//   - 命中缓存要恢复 user 子对象；用户被禁用/删除则密钥失效
//   - 无效密钥做负缓存（L1 3s / Redis 5s）防暴力枚举
//   - key_type=NULL 表示超级密钥（不绑定用户），全权限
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
	Key    map[string]any // client_keys 全字段
	User   map[string]any // 绑定用户；nil = 超级密钥
	KeyID  int
	UserID *int
	KeyType *int
	// TierMask 密钥自身声明的档位掩码（client_keys.key_tiers 原值，**未经额度裁剪**）
	//
	// 注意：运行时选源**不要**直接用这个字段，用 EffectiveTierMask。
	// 保留原值是为了「额度耗尽后能自动回落」——库里不改数据，靠运行时裁剪。
	TierMask int
	// BaseTierMask 该用户**等级**允许的档位掩码（不含额外额度）
	//
	// 用于判定「本次调用是否超出原等级」：源档位落在 TierMask 内但不在
	// BaseTierMask 内 → 属于额外额度带来的权限，需要消耗 token 并按额度折扣计价。
	BaseTierMask int
	// ExtraTierMask 额外额度当前**有效**的档位掩码（停用/过期/用尽恒为 0）
	ExtraTierMask int
	// RelayAllowed 该密钥当前能否访问**反代源**
	//
	// 两个来源任一成立：
	//	① 密钥本身是反代类型（key_type=6）
	//	② 用户等级 >= 4，或持有「有效且未用尽」的额外反代额度
	//
	// 与 ExtraTierMask 同一套回落逻辑：额度用尽/过期/停用后此项变 false，
	// 反代源当次即不再放行。库里 key_type 不动，额度恢复后自动再次生效。
	RelayAllowed bool
	// RelayOwned 反代权限是否**本来就属于该用户**（密钥类型=6 / 全权限=5 / 等级>=4）
	//
	// 与 RelayAllowed 的区别：RelayAllowed 还包含「额度临时授予」的情况。
	// 记账时必须用 RelayOwned 区分——本来就有权限的调用不该消耗额度，
	// 否则老用户调用反代会被无故扣掉一份赠送额度。
	RelayOwned bool
	// EffectiveTierMask 运行时真正生效的掩码 = TierMask & (BaseTierMask | ExtraTierMask)
	//
	// 这个「与」运算就是自动回落的实现：额度失效时 ExtraTierMask=0，
	// 于是 EffectiveTierMask 里超出等级的位被自动剔除，用户回到原等级权限。
	// 库里 key_tiers 保持不动，额度恢复后无需任何数据修复即可再次生效。
	EffectiveTierMask int
}

// ExtraOnlyTierMask 「仅因额外额度才解锁」的档位掩码
//
// 语义：密钥可用范围里，超出用户原等级的位。即
//
//	EffectiveTierMask &^ BaseTierMask
//
// 这些位只有在额度有效时才存在（见 buildClient 的与运算），因此它是
// 「额度优先选源」的判据：传 0 = 无额度或额度已失效，排序回到原样。
//
// 与 UsedExtraTier 的分工：那个回答「本次实际用了哪一档」（事后记账），
// 这个回答「哪几档是额度带来的」（事前选源）。两者都必须以「实际源档位」
// 为准，否则额度记账与额度优先会各自看到不同的真相。
//
// **反代位必须单独并入（2026-11-25 修复）**：
// 反代在掩码里是 bit4=16，但它**不在** EffectiveTierMask 里——反代权限
// 走的是 RelayAllowed 那条独立通道（见 buildClient），因为反代不是「模型档位」
// 而是「渠道类型」，KeyMaskAllowsTier 对 tier=4 恒返回 false。
//
// 后果（本次修复的 bug）：免费用户持有「仅反代」额度（tier_mask=16）时，
//   base=1、extra=16 → EffectiveTierMask = 1 & (1|16) = 1
//   ExtraOnlyTierMask = 1 &^ 1 = 0
// 于是额度优先排序完全失效、反代源永远排在普通源后面，
// 用户体感就是「给了反代额度却仍走免费档的普通源，额度轮不到消耗」。
//
// 因此这里把「额度授予的反代权限」显式补回：仅当反代权限**不是本来就有的**
// （!RelayOwned）且当前确实放行（RelayAllowed）时才算额度带来的。
// 本来就有反代权限的用户（key_type=6 / 全权限 / level>=LevelMax）不补，
// 否则他们的普通反代调用会被误记成「消耗额度」。
func (c *Client) ExtraOnlyTierMask() int {
	if c == nil {
		return 0
	}
	mask := c.EffectiveTierMask &^ c.BaseTierMask
	// 额度授予的反代权限：放行了但不是本来就有的 → 属于额度带来的
	if c.RelayAllowed && !c.RelayOwned {
		mask |= TierRelayBit
	}
	return mask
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
	uid := intPtrOf(row, "user_id")
	if uid == nil {
		row["user"] = nil // 超级密钥
		return
	}
	user, err := a.UserByID(*uid)
	if err != nil || user == nil {
		// 用户不存在/禁用 → 密钥失效
		for k := range row {
			delete(row, k)
		}
		return
	}
	row["user"] = user
}
