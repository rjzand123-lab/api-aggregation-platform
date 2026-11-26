// 本文件由 selector.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"math/rand"
	"sort"
)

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
//
// ⚠️ 这里的「免费/中等/高级/付费」是**模型名前缀的解析词表**
// （如客户端请求 `免费/gpt-4o`），属于对外接口契约。
// 2026-11-27 档位展示名改为「初级/中级/高级/专享」时**故意不改这里**：
// 改了会让所有存量客户端的模型名解析失败（404 model_not_found）。
//
// 若将来确实要换前缀，必须**同时保留新旧两套词**（新词加进来、旧词不删），
// 并给出过渡期公告——这是一次对外契约变更，不是内部改名。
func ModelTierWords() map[string]int {
	return map[string]int{
		"free": 0, "mid": 1, "high": 2, "paid": 3,
		"standard": 1, "premium": 2,
		"免费": 0, "中等": 1, "高级": 2, "付费": 3,
	}
}
