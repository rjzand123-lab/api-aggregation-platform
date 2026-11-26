// 本文件由 selector.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// ModelTierPrefixes 按当前模式的档位前缀表（生成用）
//
// ⚠️ 这里的「免费/中等/高级/付费」是**模型名前缀**（如 `免费/gpt-4o`），
// 属于对外接口契约，用户已在客户端里配好这些模型名。
// 2026-11-27 档位展示名改成「初级/中级/高级/专享」时，**故意不改这里**——
// 改了会让所有存量调用的模型名对不上，属于破坏性变更。
// 展示名与模型名前缀是两件事：前者给人看（app.TierName），后者是协议的一部分。
func (a *App) ModelTierPrefixes() []struct {
	Prefix string
	Tier   int
} {
	switch a.NamingMode() {
	case "english2":
		return []struct {
			Prefix string
			Tier   int
		}{{"free", 0}, {"standard", 1}, {"premium", 2}, {"paid", 3}}
	case "chinese", "family":
		return []struct {
			Prefix string
			Tier   int
		}{{"免费", 0}, {"中等", 1}, {"高级", 2}, {"付费", 3}}
	default:
		return []struct {
			Prefix string
			Tier   int
		}{{"free", 0}, {"mid", 1}, {"high", 2}, {"paid", 3}}
	}
}

// TierModelPrefix 档位 → 当前模式前缀（family 模式返回中文档位词，仅用于人读文案）
func (a *App) TierModelPrefix(tier int) string {
	for _, p := range a.ModelTierPrefixes() {
		if p.Tier == tier {
			return p.Prefix
		}
	}
	return "free"
}

// SplitModelPrefix 拆解模型请求名 → [裸模型名, 档位|null]
//
// 规则与 PHP 一致：前缀是档位词（任意模式都识别）→ 剥前缀并返回档位；
// family 模式下非档位词前缀视为族名前缀一并剥掉；其它模式不剥（原样返回）。
func (a *App) SplitModelPrefix(model string) (string, *int) {
	slash := strings.Index(model, "/")
	if slash < 0 {
		return model, nil
	}
	p := strings.ToLower(model[:slash])
	if tier, ok := ModelTierWords()[p]; ok {
		t := tier
		return model[slash+1:], &t
	}
	if a.NamingMode() == "family" {
		return model[slash+1:], nil
	}
	return model, nil
}

// FamilyPrefixForModel 模型族前缀：deepseek-v4-flash → deepseek；z-ai/glm-5.3-flash → glm
func FamilyPrefixForModel(mid string) string {
	base := mid
	if i := strings.LastIndex(mid, "/"); i >= 0 {
		base = mid[i+1:]
	}
	seg := base
	if i := strings.Index(base, "-"); i >= 0 {
		seg = base[:i]
	}
	seg = strings.ToLower(seg)
	if len(seg) < 2 || (seg[0] >= '0' && seg[0] <= '9') {
		seg = strings.ToLower(base)
	}
	return seg
}

// ModelIDForTier 生成模型对外完整 ID
// family 模式=模型族前缀（deepseek/xxx），其余=当前模式档位前缀（free/xxx）
func (a *App) ModelIDForTier(tier int, mid string) string {
	if a.NamingMode() == "family" {
		return FamilyPrefixForModel(mid) + "/" + mid
	}
	return a.TierModelPrefix(tier) + "/" + mid
}

// ExposeBareModelIDs 是否额外兼容裸名调用（默认 1，旧客户端过渡）
func (a *App) ExposeBareModelIDs() bool {
	return a.SettingGet("expose_bare_model_ids", "1") == "1"
}
