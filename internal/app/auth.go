// 客户端密钥鉴权（Bearer / x-api-key）+ 三级缓存（L1 进程内 10s → Redis 15s → DB）。
// 豁免：211 行（200 目标线之上，240 死线之下）。原因：Client 结构体（约 85 行，字段语义注释占大半）+ ExtractClientKey / HashKey / AuthBearer / resolveClient / resolveUserInto 构成同一条「密钥→客户端上下文」链路，字段定义与其组装逻辑分开会让权限口径难核对。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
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
	// PlanTierMask 档位月卡当前开放的档位（0 = 没有月卡或已过期）
	//
	// **与 ExtraTierMask 分开存，不能合并**：两者语义不同，且必须能从
	// EffectiveTierMask 的差集里排掉——ExtraOnlyTierMask 的语义是
	// 「靠额度包才拿到的档位」（要扣包内 token），月卡带来的档位**不扣包**
	// （它根本不是一个包）。合并成一个字段会让月卡用户每调一次高档源
	// 都被判定「消耗额度包」，去扣一份他可能根本没有的包量。
	PlanTierMask int
	// EffectiveTierMask 运行时真正生效的掩码
	//
	// **2026-11-27 口径修正（需求方明确）**：权限的唯一来源是密钥**勾选的档位**，
	// 等级只决定「跨档要加多少价」（crosstier.go），**不再授予档位**。
	//
	//	未锁定（默认）→ TierMask | ExtraTierMask | PlanTierMask   勾选 + 资源包 + 月卡
	//	已锁定        → TierMask | PlanTierMask                    只用勾选 + 月卡，资源包先不动
	//
	// 月卡（PlanTierMask）在**锁定状态下也叠加**：锁定的语义是
	// 「先别动我的额度包」（见 TierLocked 注释），不是「别用我买的月卡」。
	// 月卡是买来的档位本身，锁掉等于用户付了钱却用不了。
	//
	// 旧实现把等级掩码 base 并进来（`base | extra | key_tiers`），而
	// UserAllowedTierMask(3)=15，于是**最高等级用户勾什么都等于全档位**，
	// 密钥弹窗里勾的档位形同虚设——这正是「设了最高+高级却一直走初级」的根因。
	EffectiveTierMask int
	// TierLocked 该密钥是否勾了「暂不使用资源包」
	//
	// 需求原话：「假如说有额度包了，但是我不想先使用额度包的，那么就需要打开这个功能」。
	//
	// 语义**不是**「限制档位范围」（旧注释的理解），而是「本次先别动我的额度包」：
	// 勾上后运行时掩码只取密钥勾选的档位，额外额度包一律不参与。
	TierLocked bool
	// GrantExhaustStop 额度包用尽后是否「用完即停」（2026-12-05 方案 A）
	//
	// 来源：client_keys.grant_exhaust_action，0=stop（默认）/ 1=balance。
	//
	//	true  → 包用尽即拒绝，即便余额有钱（免费用户默认）
	//	false → 包用尽后回落余额继续扣费（用户显式打开）
	//
	// ## 为什么默认 true（停）
	//
	// 判错方向必须偏「不花钱」：判成停但用户想花，他打开开关即可；
	// 判成扣钱但用户想停，就是静默扣钱 —— 那是资损 + 客诉。
	// 存量密钥全部默认停，保证升级后不会有人被意外扣钱。
	//
	// ## 与 TierLocked 的区别
	//
	//	TierLocked          有包时「先别动我的包」，走余额（有包也可能扣钱）
	//	GrantExhaustStop    包**用完之后**怎么办：停，还是继续扣
	//
	// 两者正交，可以同时存在。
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
