// 调度成本与权重策略：成本优先(80)与加权调度(90)。
package app

import (
	"math/rand"
	"sort"
)

// markOrder 统一给候选打上策略排名与策略名。
func markOrder(cands []DispatchCandidate, order int, name string) []DispatchCandidate {
	for i := range cands {
		cands[i].StrategyRank = order
		cands[i].Strategy = name
	}
	return cands
}

// applyCostStrategy order 80：按 model_meta.multiplier（价格代理指标）升序；无数据排后。
func applyCostStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if len(cands) == 0 {
		return cands
	}
	out := append([]DispatchCandidate(nil), cands...)
	sort.SliceStable(out, func(i, j int) bool {
		ci, cj := out[i].Cost, out[j].Cost
		ki, kj := ci >= 0, cj >= 0
		if ki != kj {
			return ki
		}
		if ki && ci != cj {
			return ci < cj
		}
		return false
	})
	for i := range out {
		out[i].StrategyRank = StrategyOrderCost
		out[i].Strategy = StrategyCost
		out[i].Score = dispatchCostScore(out[i].Cost)
	}
	return out
}

// dispatchCostScore 成本分：倍率越低分越高；未知为 0。
func dispatchCostScore(cost float64) float64 {
	if cost < 0 {
		return 0
	}
	return 1 / (1 + cost)
}

// effectiveWeight 计算有效权重：channel=渠道、account=账号、
// channel_then_account=渠道权重×账号权重（缺省均按 100；0 仅保底）。
func effectiveWeight(channelWeight, accountWeight int, weightSource string) int {
	if channelWeight < 0 {
		channelWeight = 0
	}
	if accountWeight < 0 {
		accountWeight = 0
	}
	switch weightSource {
	case WeightSourceChannel:
		return channelWeight
	case WeightSourceAccount:
		return accountWeight
	default:
		return channelWeight * accountWeight
	}
}

// dispatchCandidateWeight 按配置来源算候选权重。
func dispatchCandidateWeight(ctx *DispatchContext, c DispatchCandidate) int {
	src := ""
	if ctx != nil {
		src = ctx.Config.WeightSource
	}
	if src == "" {
		src = WeightSourceChannelThenAccount
	}
	return effectiveWeight(c.ChannelWeight, c.AccountWeight, src)
}

// applyWeightedStrategy order 90：正权重候选加权随机排序（无放回抽样），
// 0 权重仅作保底排在正权重之后；全 0 退化为原顺序（留待轮询/顺序兜底）。
//
// 手动指定时权重不生效（§5.2 规则写死）；随机源来自 ctx.Rand，固定种子可复现。
func applyWeightedStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if len(cands) == 0 {
		return cands
	}
	if ctx != nil && ctx.Req.Manual != nil {
		return markOrder(cands, StrategyOrderWeighted, StrategyWeighted)
	}
	type weighted struct {
		cand   DispatchCandidate
		weight int
	}
	pos := make([]weighted, 0, len(cands))
	zero := make([]DispatchCandidate, 0, len(cands))
	totalW := 0
	for _, c := range cands {
		w := dispatchCandidateWeight(ctx, c)
		if w > 0 {
			pos = append(pos, weighted{cand: c, weight: w})
			totalW += w
		} else {
			zero = append(zero, c)
		}
	}
	if len(pos) == 0 {
		out := markOrder(append([]DispatchCandidate(nil), cands...), StrategyOrderWeighted, StrategyWeighted)
		for i := range out {
			out[i].Score = 0
		}
		return out
	}
	rnd := (*rand.Rand)(nil)
	if ctx != nil {
		rnd = ctx.Rand
	}
	if rnd == nil {
		rnd = rand.New(rand.NewSource(1))
	}
	out := make([]DispatchCandidate, 0, len(cands))
	total := totalW
	for len(pos) > 0 {
		pick := rnd.Intn(total)
		acc, idx := 0, 0
		for i, it := range pos {
			acc += it.weight
			if pick < acc {
				idx = i
				break
			}
		}
		out = append(out, pos[idx].cand)
		total -= pos[idx].weight
		pos = append(pos[:idx], pos[idx+1:]...)
	}
	out = append(out, zero...)
	markOrder(out, StrategyOrderWeighted, StrategyWeighted)
	for i := range out {
		w := dispatchCandidateWeight(ctx, out[i])
		if totalW > 0 {
			out[i].Score = float64(w) / float64(totalW)
		} else {
			out[i].Score = 0
		}
	}
	return out
}
