// 源查询与缓存（APCu 5s → Redis 60s → DB）。
//
// 与 PHP 的 common/source-cache.php 对齐。这里是选源的唯一数据入口，
// 所有过滤（权限/模型/限流/冷却）都建立在这份列表之上。
package app

import (
	"encoding/json"
	"sort"
	"time"
)

// SourcesEnabled 全部启用源（按 priority, id 升序）
func (a *App) SourcesEnabled() []map[string]any {
	if v, ok := a.l1.get("sources_enabled"); ok {
		if rows, ok := v.([]map[string]any); ok {
			return rows
		}
	}
	if cached, err := a.Redis.Get("sources_enabled"); err == nil && cached != "" {
		var rows []map[string]any
		if json.Unmarshal([]byte(cached), &rows) == nil {
			a.l1.set("sources_enabled", rows, 5*time.Second)
			return rows
		}
	}
	rows, err := a.DB.Query("SELECT * FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC")
	if err != nil {
		return nil
	}
	if b, err := json.Marshal(rows); err == nil {
		a.Redis.SetEX("sources_enabled", 60, string(b))
	}
	a.l1.set("sources_enabled", rows, 5*time.Second)
	return rows
}

// SourceByID 按 id 取单个启用源；不存在返回 nil
//
// 用于探测上游能力等需要单源完整配置的场景。直接复用 SourcesEnabled 的
// 全字段行（SELECT *），不做二次查询，避免与选源路径读到不同数据。
func (a *App) SourceByID(sourceID int) map[string]any {
	for _, s := range a.SourcesEnabled() {
		if intOf(s, "id") == sourceID {
			return s
		}
	}
	return nil
}

// SourcesForUser 当前用户可见源：自有源优先，再全局源
func (a *App) SourcesForUser(userID *int) []map[string]any {
	all := a.SourcesEnabled()
	if userID == nil {
		out := make([]map[string]any, 0, len(all))
		for _, s := range all {
			if intPtrOf(s, "user_id") == nil {
				out = append(out, s)
			}
		}
		return out
	}
	own := make([]map[string]any, 0, 4)
	global := make([]map[string]any, 0, len(all))
	for _, s := range all {
		suid := intPtrOf(s, "user_id")
		if suid != nil && *suid == *userID {
			own = append(own, s)
		} else if suid == nil {
			global = append(global, s)
		}
	}
	return append(own, global...)
}

// OwnSources 某用户**自有**源（api_sources.user_id = 该用户）
//
// 与 SourcesForUser 的区别：那个是「路由视角」（本人源 + 全部全局源，用于选源），
// 这个是「管理视角」（只有本人建的源）。
//
// 用户端「我的 API 源」页面必须用这个：全局源属于管理员后台配置，含上游
// base_url / 真实模型名 / model_map / model_aliases，返回给普通用户等于泄露
// 管理端的整份渠道清单（实际发生过）。而该页面的编辑/测试/删除全都按
// user_id 校验归属，全局源在那里本来就不可操作，列出来只有害处。
//
// nil 或 <=0 的 userID 一律返回空（全局源没有「本人」语义）。
//
// 这里**不过滤 status**：用户端「我的 API 源」要能看到自己停用的源并重新启用，
// 前端还按 status 统计「启用 N · 停用 N」。SourcesEnabled 只取 status=1，
// 直接复用它会让停用源从列表里彻底消失（用户以为被删了）。
func (a *App) OwnSources(userID *int) []map[string]any {
	if userID == nil || *userID <= 0 {
		return nil
	}
	rows, err := a.DB.Query(
		"SELECT * FROM api_sources WHERE user_id = ? ORDER BY priority ASC, id ASC", *userID)
	if err != nil {
		return nil
	}
	return rows
}

// SourceSupports 源是否支持该模型（models 含 "*" 或明确列出）
//
// 模块 F（源级别名）：声明了该别名的源同样算「支持」。
// 例如源 models=["deepseek-v4.1-flash"]、别名 {"deepseek-v4.1-flash":"deepseek-flash"}，
// 客户端请求 deepseek-flash 时本源必须进候选——否则别名永远选不到这个源，
// 「跨上游同名故障转移」就不成立。真名请求依旧可用（显式名字优先）。
func SourceSupports(src map[string]any, model string) bool {
	models := jsonStrings(strOf(src, "models"))
	if models == nil || hasWildcard(models) {
		return true
	}
	for _, m := range models {
		if m == model {
			return true
		}
	}
	// 别名命中：本源某个模型对外就叫这个名字
	if _, ok := SourceModelByAlias(src, model); ok {
		return true
	}
	return false
}

// SourceRouteAllowed 当前密钥能否路由到该源
//
// 反代权限在此**自动解析**（按 userID 查该用户的等级与额外额度），
// 因此所有既有调用点无需改签名就能获得「额度授予的反代权限」。
//
// 为什么不要求调用方传 relayAllowed：这条路径有 10+ 个调用点
// （选源/备源/冷却扫描/模型列表/族名解析），任何一处漏传都会造成
// 「有的接口能用反代、有的不能」的不一致。把判定收口到本函数，
// 调用方只关心「这个源能不能用」，不必关心反代是怎么算出来的。
func (a *App) SourceRouteAllowed(keyType *int, src map[string]any, userID *int, tierMask *int) bool {
	// 用户自有/赞助绑定的源：不看档位，绑上即用
	suid := intPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, a.userRelayAllowed(userID))
}

// userRelayAllowed 按用户 ID 判定反代权限（等级 >= 4 或持有有效反代额度）
//
// 超级密钥（userID=nil）返回 false 不表示「无权限」——它在
// SourceAllowedForRelay 里因 keyType=nil 已直接放行，这里不必重复。
func (a *App) userRelayAllowed(userID *int) bool {
	if userID == nil || *userID <= 0 {
		return false
	}
	if u, err := a.UserByID(*userID); err == nil && u != nil {
		if intOf(u, "level") >= 4 {
			return true
		}
	}
	return a.UserExtraRelayAllowed(*userID)
}

// SourceRouteAllowedRelay 带「反代权限」的版本
//
// relayAllowed 由调用方按「用户等级 >= 4 或持有有效反代额度」算出
// （见 App.ClientRelayAllowed）。为什么要单独传参而不是塞进 keyType：
//
//	keyType 是密钥的**固有属性**（建密钥时定死，存库），而反代额度是
//	**会失效的临时授权**（token 用完就收回）。把额度折算进 keyType 就等于
//	把临时授权写进固有属性，额度失效后必须回头改库才能收回——那正是
//	我们极力避免的「需要补偿的中间态」。
//
// 传参则每次请求实时算，额度失效当次即回落。
func (a *App) SourceRouteAllowedRelay(keyType *int, src map[string]any, userID *int, tierMask *int, relayAllowed bool) bool {
	suid := intPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, relayAllowed)
}

// SourceAllowedFor 纯档位/反代权限判定（不含额外额度带来的反代权限）
func (a *App) SourceAllowedFor(keyType *int, src map[string]any, tierMask *int) bool {
	return a.SourceAllowedForRelay(keyType, src, tierMask, false)
}

// SourceAllowedForRelay 纯档位/反代权限判定，可叠加「额度授予的反代权限」
//
// relayAllowed=true 表示该用户因持有有效额外额度而临时获得反代权限，
// 效果等同于 key_type=6。额度失效后传 false，反代源立即不再放行（自动回落）。
func (a *App) SourceAllowedForRelay(keyType *int, src map[string]any, tierMask *int, relayAllowed bool) bool {
	// 反代判定有两条来源（2026-11-23，需求第 5 条）：
	//   ① 协议是反代协议（trae/workbuddy/...）—— 既有行为，保持不变
	//   ② 档位显式声明为 tier=4（反代）—— 新增途径，让普通协议的源也能被
	//      声明为「只给反代密钥用」（例如某家要求固定客户端指纹的渠道）
	relay := IsRelaySource(src) || intOf(src, "tier") == TierRelay
	if relay {
		// 反代源只对反代类型密钥开放；超级密钥(nil)、全权限(5) 同样放行。
		// relayAllowed：额度临时授予的反代权限（等同 key_type=6）
		return relayAllowed || (keyType != nil && *keyType == KEYTypeRelay) || keyType == nil || (keyType != nil && *keyType == 5)
	}
	tier := intOf(src, "tier")
	// 反代类型密钥可调用普通源：按该密钥携带的档位掩码判定
	if keyType != nil && *keyType == KEYTypeRelay {
		return tierMask != nil && KeyMaskAllowsTier(*tierMask, tier)
	}
	if tierMask != nil {
		return KeyMaskAllowsTier(*tierMask, tier)
	}
	return KeyTypeAllowsTier(keyType, tier)
}

// ---------------------------------------------------------------- 源密钥

// SourceKeysEnabled 某源启用中的上游密钥；附带冷却恢复（连续失败且已过 60s 的重置）
func (a *App) SourceKeysEnabled(sourceID int) []map[string]any {
	procKey := "sk:" + itoa(sourceID)
	if v, ok := a.l1.get(procKey); ok {
		if rows, ok := v.([]map[string]any); ok {
			return rows
		}
	}
	redisKey := "source_keys:" + itoa(sourceID)
	if cached, err := a.Redis.Get(redisKey); err == nil && cached != "" {
		var keys []map[string]any
		if json.Unmarshal([]byte(cached), &keys) == nil {
			a.recoverCooledKeys(keys, redisKey)
			a.l1.set(procKey, keys, 10*time.Second)
			return keys
		}
	}
	keys, err := a.DB.Query(
		"SELECT * FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC", sourceID)
	if err != nil {
		return nil
	}
	a.recoverCooledKeys(keys, "")
	if b, err := json.Marshal(keys); err == nil {
		a.Redis.SetEX(redisKey, 30, string(b))
	}
	a.l1.set(procKey, keys, 10*time.Second)
	return keys
}

// recoverCooledKeys 重置「连续失败但已超过 60s 未使用」的密钥，使其重新参与轮换。
// 与 PHP 的 recover_cooled_keys 一致：只清 consecutive_fail，不动其它状态。
func (a *App) recoverCooledKeys(keys []map[string]any, redisKey string) {
	now := time.Now()
	cutoff := now.Add(-60 * time.Second)
	var toReset []int
	for _, k := range keys {
		cf := intOf(k, "consecutive_fail")
		if cf <= 0 {
			continue
		}
		lastUsed := strOf(k, "last_used")
		if lastUsed == "" {
			toReset = append(toReset, intOf(k, "id"))
			continue
		}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", lastUsed, a.loc); err == nil {
			if t.Before(cutoff) {
				toReset = append(toReset, intOf(k, "id"))
			}
		}
	}
	if len(toReset) == 0 {
		return
	}
	for _, id := range toReset {
		a.DB.Exec("UPDATE source_keys SET consecutive_fail = 0 WHERE id = ?", id)
	}
	for i := range keys {
		for _, id := range toReset {
			if intOf(keys[i], "id") == id {
				keys[i]["consecutive_fail"] = int64(0)
			}
		}
	}
	if redisKey != "" {
		if b, err := json.Marshal(keys); err == nil {
			a.Redis.SetEX(redisKey, 30, string(b))
		}
	}
}

// SourceMapModel 源级模型映射（客户端模型名 → 上游模型名）
//
// 两级，顺序固定：
//  1. 别名层（模块 F）：请求名是本源的别名 → 换成源内真实模型名。
//     源 A 真名 deepseek-v4.1-flash、别名 deepseek-flash；客户端请求 deepseek-flash 时
//     先落到 deepseek-v4.1-flash。
//  2. 映射层（model_map）：源内模型名 → 上游真实名字。
//     若别名层已换过名，model_map 以**换后的真名**为键（别名键不再参与），
//     这样「deepseek-v4.1-flash → DeepSeek-V4.1-Flash」这种大小写映射照样生效；
//     别名与 model_map 混用时不至于互相覆盖。
func SourceMapModel(src map[string]any, model string) string {
	mapped := model
	// 真名优先：请求名已经是本源真实模型名时不走别名层，
	// 避免「别名恰好与本源另一模型的真名相同」时请求被劫持到别的模型。
	if !SourceDeclaresRealModel(src, model) {
		if real, ok := SourceModelByAlias(src, model); ok {
			mapped = real
		}
	}
	m := jsonMap(strOf(src, "model_map"))
	if v, ok := m[mapped]; ok {
		return v
	}
	return mapped
}

// SourceVisionModels 源的视觉模型列表（去掉 "*"）
func SourceVisionModels(src map[string]any) []string {
	list := jsonStrings(strOf(src, "vision_models"))
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v != "*" {
			out = append(out, v)
		}
	}
	return out
}

// SourceHasVision 源是否支持视觉
func SourceHasVision(src map[string]any) bool {
	return len(SourceVisionModels(src)) > 0
}

// SourceModelVisionCapable 源是否对该模型支持视觉
func SourceModelVisionCapable(src map[string]any, model string) bool {
	list := jsonStrings(strOf(src, "vision_models"))
	for _, v := range list {
		if v == "*" || v == model {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- 排序

// SourceCandidatesSort 候选源排序：额度优先 → 免费 → 速度 → priority → id
// 同分用 id 兜底，避免排序不稳定导致选源抖动。
//
// extraMask 是「仅因额外额度才解锁」的档位掩码（0 = 无额度，走原排序）。
//
// 为什么额度要排在最前（2026-11-24 需求）：用户被赠送高级档额度时，
// 若同一模型在免费档与高级档都有源，按「免费优先」永远选免费档，
// 额度一个 token 都消耗不到，用户体感是「它根本没用我的赠送额度」。
// 因此有额度时把额度解锁的档位提到最前，额度用尽后 extraMask 变 0，
// 排序自动回到免费优先 = 自动回落，无需额外的回落补偿逻辑。
func (a *App) SourceCandidatesSort(cands []map[string]any, model string, extraMask int) []map[string]any {
	meta := a.ModelMetaAll()
	// extraOn 某源的档位是否属于「额度解锁」的档位
	//
	// 反代档（tier=4）不在位掩码范围内（见 tiers.go 的 KeyMaskAllowsTier），
	// 因此不参与额度优先排序——它的放行由 SourceAllowedForRelay 单独判定。
	extraOn := func(src map[string]any) bool {
		if extraMask == 0 {
			return false
		}
		tier := intOf(src, "tier")
		if tier < 0 || tier > 3 {
			return false
		}
		return extraMask&(1<<uint(tier)) != 0
	}
	sort.SliceStable(cands, func(i, j int) bool {
		// 额度优先：额度解锁档位的源排在前面
		if ai, bj := extraOn(cands[i]), extraOn(cands[j]); ai != bj {
			return ai
		}
		ai, bi := intOf(cands[i], "id"), intOf(cands[j], "id")
		ma := meta[ai][model]
		mb := meta[bi][model]
		af, bf := 0, 0
		if ma != nil {
			af = ma.IsFree
		}
		if mb != nil {
			bf = mb.IsFree
		}
		if af != bf {
			return bf < af // 免费优先
		}
		as, bs := 0, 0
		if ma != nil {
			as = ma.SpeedMs
		}
		if mb != nil {
			bs = mb.SpeedMs
		}
		if as != bs {
			// 未测速（0）视为最慢
			an, bn := as, bs
			if an == 0 {
				an = 1 << 30
			}
			if bn == 0 {
				bn = 1 << 30
			}
			return an < bn
		}
		ap, bp := intOf(cands[i], "priority"), intOf(cands[j], "priority")
		if ap != bp {
			return ap < bp
		}
		return ai < bi
	})
	return cands
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
