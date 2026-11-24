// 选源逻辑：候选过滤、排序、auto 随机、裸名解析。
//
// 严格对齐 PHP 的 common/source-selector.php 与 v1/model-selector.php：
// 候选顺序 = 免费优先 → 速度快优先 → priority → id，保证主源与备源口径一致。
package app

import (
	"math/rand"
	"sort"
	"strings"
)

// SelectCtx 选源上下文
type SelectCtx struct {
	KeyType   *int
	UserID    *int
	TierMask  *int
	HasVision bool
	// ExtraTierMask 额外额度当前开放的档位掩码（仅「因额度才解锁」的位）
	//
	// 用途：额度优先（2026-11-24 需求）。用户持有额外额度时，若同一模型在
	// 「原等级档位」与「额度解锁档位」都有源，应优先走额度解锁的那条，
	// 否则额度永远轮不到消耗（排序是免费优先，贵的档永远排后面）。
	//
	// 传 0（或缺省）→ 完全保持原排序，旧调用点行为不变。
	// 额度用尽/过期时由调用方传 0 即可自动回到「免费优先」，不需要额外回落逻辑。
	ExtraTierMask int
	// TierHint 显式档位约束（来自「免费/模型」这类前缀）。
	// 缺这个字段会导致带前缀的调用忽略档位——实测「中等/glm-5.3-flash」
	// 在无 tier=1 源时仍被放行，而 PHP 返回 503。
	TierHint *int
	// RelayAllowed 用户是否因「等级>=4 或持有有效反代额度」而可访问反代源
	//
	// 缺省 false：不带这个字段的旧调用点行为完全不变（只有 key_type=6
	// 的密钥能进反代源），因此加字段不会无意中放权。
	RelayAllowed bool
}

// SourceCandidates 统一候选源列表：过滤（档位/权限/模型/限流/冷却）后排序
func (a *App) SourceCandidates(model string, excludeIds []int, ctx SelectCtx) []map[string]any {
	skip := make(map[int]bool, len(excludeIds))
	for _, id := range excludeIds {
		skip[id] = true
	}
	// abilities 物化索引：开关开启时先用索引缩小候选。
	// 索引未命中必须回退线性扫描——索引可能没重建、或该源是 '*' 透传源，
	// 否则会出现「明明有可用源却报 503」。
	var abilityIDs map[int]bool
	if a.RouteUseAbilities() {
		if ids, ok := a.SelectorAbilityIDs(model); ok {
			abilityIDs = ids
		}
	}

	cands := make([]map[string]any, 0, 8)
	for _, src := range a.SourcesForUser(ctx.UserID) {
		sid := intOf(src, "id")
		// 显式档位约束：只保留该档位的源
		if ctx.TierHint != nil && intOf(src, "tier") != *ctx.TierHint {
			continue
		}
		if skip[sid] {
			continue
		}
		// 索引过滤：只对「公共源」生效。用户自有源由用户端路由直接改写，
		// 没有重建钩子，用索引会漏掉它们。
		if abilityIDs != nil && src["user_id"] == nil && !abilityIDs[sid] {
			continue
		}
		if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
			continue
		}
		if !SourceSupports(src, model) {
			continue
		}
		if a.SourceRateLimited(sid, model) {
			continue
		}
		if a.SourceCooldownActive(sid) {
			continue
		}
		cands = append(cands, src)
	}
	if len(cands) == 0 {
		return nil
	}
	return a.SourceCandidatesSort(cands, model, ctx.ExtraTierMask)
}

// PickSource 主源：排序后的第一个候选
func (a *App) PickSource(model string, ctx SelectCtx) map[string]any {
	c := a.SourceCandidates(model, nil, ctx)
	if len(c) == 0 {
		return nil
	}
	return c[0]
}

// PickSourceAfter 备源：排除指定源后排序最靠前的候选
func (a *App) PickSourceAfter(model string, excludeID int, ctx SelectCtx) map[string]any {
	c := a.SourceCandidates(model, []int{excludeID}, ctx)
	if len(c) == 0 {
		return nil
	}
	return c[0]
}

// SourceTierBlocked 是否存在「支持该模型但档位不允许」的源（用于给出 403 而非 503）
func (a *App) SourceTierBlocked(model string, ctx SelectCtx) bool {
	for _, src := range a.SourcesForUser(ctx.UserID) {
		if !SourceSupports(src, model) {
			continue
		}
		if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
			return true
		}
	}
	return false
}

// PickRandomSource auto 模式：免费+快优先，随机退化为排序后取最优
func (a *App) PickRandomSource(ctx SelectCtx) (map[string]any, string) {
	cands := make([]map[string]any, 0, 8)
	for _, src := range a.SourcesForUser(ctx.UserID) {
		if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
			continue
		}
		if a.SourceRateLimited(intOf(src, "id"), "") {
			continue
		}
		if a.SourceCooldownActive(intOf(src, "id")) {
			continue
		}
		if ctx.HasVision && !SourceHasVision(src) {
			continue
		}
		cands = append(cands, src)
	}
	if len(cands) == 0 {
		return nil, ""
	}
	meta := a.ModelMetaAll()

	// 每个源取「该源所有模型中最优」的 free/speed 组合分
	scoreOf := func(src map[string]any) int {
		models := jsonStrings(strOf(src, "models"))
		if models == nil {
			return 0
		}
		sid := intOf(src, "id")
		best := 0
		isFree := 0
		for _, m := range models {
			if m == "*" {
				continue
			}
			mm := meta[sid][m]
			if mm == nil {
				continue
			}
			if mm.IsFree > isFree {
				isFree = mm.IsFree
			}
			if mm.SpeedMs > 0 && (best == 0 || mm.SpeedMs < best) {
				best = mm.SpeedMs
			}
		}
		if best == 0 {
			best = 1000000
		}
		return isFree*1000000 + best // 免费优先于速度
	}
	sort.SliceStable(cands, func(i, j int) bool {
		si, sj := scoreOf(cands[i]), scoreOf(cands[j])
		if si != sj {
			return si < sj
		}
		return intOf(cands[i], "priority") < intOf(cands[j], "priority")
	})

	src := cands[0]
	models := jsonStrings(strOf(src, "models"))
	model := ""
	if models != nil && !(len(models) == 1 && models[0] == "*") {
		real := make([]string, 0, len(models))
		for _, m := range models {
			if m != "*" {
				real = append(real, m)
			}
		}
		if ctx.HasVision {
			vision := SourceVisionModels(src)
			if len(vision) > 0 {
				filtered := make([]string, 0, len(real))
				vset := map[string]bool{}
				for _, v := range vision {
					vset[v] = true
				}
				for _, m := range real {
					if vset[m] {
						filtered = append(filtered, m)
					}
				}
				if len(filtered) > 0 {
					real = filtered
				}
			}
		}
		// auto 不应选到后台已隐藏（status=0）的模型；全部隐藏时保留原候选
		if len(real) > 0 {
			hidden := map[string]bool{}
			for name, row := range a.ModelCatalogAll() {
				if intOf(row, "status") != 1 {
					hidden[name] = true
				}
			}
			if len(hidden) > 0 {
				visible := make([]string, 0, len(real))
				for _, m := range real {
					if !hidden[m] {
						visible = append(visible, m)
					}
				}
				if len(visible) > 0 {
					real = visible
				}
			}
		}
		if len(real) > 0 {
			// PHP 用 array_rand；这里用 crypto 级随机不合适，用时间播种的均匀选择
			model = real[randIndex(len(real))]
		}
	}
	if model == "" {
		model = strOf(src, "name")
	}
	return src, model
}

// randIndex 返回 [0,n) 的索引。
// 用途仅是 auto 模式的模型负载均衡，不涉及安全，因此用 crypto/rand 反而浪费；
// 这里用 math/rand 的全局源（并发安全）。
func randIndex(n int) int {
	if n <= 1 {
		return 0
	}
	return rand.Intn(n)
}

// ---------------------------------------------------------------- 档位词与模型 ID

// NamingModes 支持的命名模式
var NamingModes = []string{"english", "english2", "chinese", "family"}

// NamingMode 当前命名模式（settings.naming_mode，缺省 english）
func (a *App) NamingMode() string {
	m := a.SettingGet("naming_mode", "english")
	for _, v := range NamingModes {
		if v == m {
			return m
		}
	}
	return "english"
}

// ModelTierWords 档位词全表（解析用：所有模式都识别）
func ModelTierWords() map[string]int {
	return map[string]int{
		"free": 0, "mid": 1, "high": 2, "paid": 3,
		"standard": 1, "premium": 2,
		"免费": 0, "中等": 1, "高级": 2, "付费": 3,
	}
}

// ModelTierPrefixes 按当前模式的档位前缀表（生成用）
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
