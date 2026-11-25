// 本文件由 sources.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"sort"
)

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
