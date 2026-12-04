// 本文件由 sources.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"time"
)

// SourceAllowedFor 纯档位/反代权限判定（不含额外额度带来的反代权限）
func (a *App) SourceAllowedFor(keyType *int, src map[string]any, tierMask *int) bool {
	return a.SourceAllowedForRelay(keyType, src, tierMask, false)
}

// SourceAllowedForRelay 纯档位/反代权限判定，可叠加「额度授予的反代权限」
//
// relayAllowed=true 表示该用户因持有有效额外额度而临时获得反代权限，
// 效果等同于 key_type=6。额度失效后传 false，反代源立即不再放行（自动回落）。
//
// **2026-11-26 修正：反代「协议」不再自动等于反代「档位」**
//
// 旧实现用 `IsRelaySource(src) || tier==4` 判定，等于「只要是反代协议
// （workbuddy/trae/kiro…），不管弹窗里模型分类选了什么，一律只认反代密钥」。
// 后果：管理员把 WorkBuddy 的「模型分类」选成「高级模型」，高级密钥依然调不动，
// 那个下拉对反代渠道形同虚设——与「分类决定哪个档位密钥可调」的文案自相矛盾。
//
// 现在**只看档位**：tier=0..3 的源按档位掩码判定。
// 协议归属（列表页归类、账号/积分机制）仍由 IsRelaySource 决定，
// 那是「渠道形态」不是「访问权限」。
//
// **2026-11-27 修正：反代渠道（tier=4）等于最高档，不再要求反代密钥**
//
// 需求原话：「反代渠道现在等于最高等级的……初级也可以调用，但是是走阶梯的，
// 反正我们有倍率在那儿」。于是：
//
//	tier=4 的源 → 用「最高档位」（bit3）判定，与 tier=3 完全一致
//
// 即：勾了「最高」的密钥（含初级用户的密钥）就能调反代渠道，
// 按跨档倍率（×2.0）计费；不再需要 key_type=6 或等级达最高。
// relayAllowed 参数保留——它现在还用于「额度是否被本次调用消耗」的记账判定
// （见 grantbridge.go 的 SourceConsumesExtraGrant），删掉会丢掉那个语义。
func (a *App) SourceAllowedForRelay(keyType *int, src map[string]any, tierMask *int, relayAllowed bool) bool {
	tier := intOf(src, "tier")
	// 反代渠道：按最高档位放行（TierEffective 把 4 折算成 3）
	if tier == TierRelay {
		// 超级密钥 / 全权限密钥：天然放行
		if keyType == nil || *keyType == 5 {
			return true
		}
		// 有档位掩码：按「最高档」（bit3）判定
		if tierMask != nil {
			return KeyMaskAllowsTier(*tierMask, TierRelay)
		}
		// 无掩码的旧密钥（只有 key_type）：按 key_type 语义回退。
		//
		// **不能用 `*keyType >= LevelMax`**：LevelMax=3 是**用户等级**的顶格，
		// 而 key_type=3 是「通用」类型（只能调 tier<=2），两者数值撞车。
		// 那样写会把「通用密钥」误判成有反代权限——静默提权。
		// 只有 5（全权限，上面已放行）与 6（反代）才真正具备反代访问权。
		return relayAllowed || *keyType == KEYTypeRelay
	}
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
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", lastUsed, a.locOrUTC()); err == nil {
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