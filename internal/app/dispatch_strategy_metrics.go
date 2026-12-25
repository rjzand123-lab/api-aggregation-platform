// 调度指标策略：最少并发(110)、最低延迟(120)、成功率优先(130)。
package app

import (
	"sort"
	"time"
)

const (
	dispatchSuccessMinSamples = 10
	dispatchSuccessNeutral    = 0.5
)

// applyLeastConcurrencyStrategy order 110：按当前并发升序（相等保持原顺序）。
func applyLeastConcurrencyStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if len(cands) == 0 {
		return cands
	}
	out := append([]DispatchCandidate(nil), cands...)
	for i := range out {
		if ctx != nil && out[i].AccountID > 0 {
			out[i].Concurrency = ctx.accountConcurrency(out[i].AccountID)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Concurrency < out[j].Concurrency })
	for i := range out {
		out[i].Score = dispatchConcurrencyScore(out[i].Concurrency)
	}
	return markOrder(out, StrategyOrderLeastConcurrency, StrategyLeastConcurrency)
}

// dispatchConcurrencyScore 并发分：并发越低分越高。
func dispatchConcurrencyScore(cur int) float64 {
	if cur <= 0 {
		return 1
	}
	return 1 / (1 + float64(cur))
}

// applyLowestLatencyStrategy order 120：按历史延迟升序；无数据（<=0）排后。
func applyLowestLatencyStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if len(cands) == 0 {
		return cands
	}
	out := append([]DispatchCandidate(nil), cands...)
	sort.SliceStable(out, func(i, j int) bool {
		li, lj := out[i].LatencyMs, out[j].LatencyMs
		ki, kj := li > 0, lj > 0
		if ki != kj {
			return ki
		}
		if ki && li != lj {
			return li < lj
		}
		return false
	})
	for i := range out {
		if out[i].LatencyMs > 0 {
			out[i].Score = 1 / (1 + float64(out[i].LatencyMs)/1000.0)
		} else {
			out[i].Score = 0
		}
	}
	return markOrder(out, StrategyOrderLowestLatency, StrategyLowestLatency)
}

// applySuccessRateStrategy order 130：近窗口成功率降序；样本不足用中性值 0.5。
func applySuccessRateStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if len(cands) == 0 {
		return cands
	}
	out := append([]DispatchCandidate(nil), cands...)
	for i := range out {
		out[i].SuccessRate = dispatchSuccessRate(ctx, out[i])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SuccessRate > out[j].SuccessRate })
	for i := range out {
		out[i].Score = out[i].SuccessRate
	}
	return markOrder(out, StrategyOrderSuccessRate, StrategySuccessRate)
}

// dispatchSuccessRate 成功率取值：注入指标 > 近 200 条 request_logs（样本 <10 中性）。
func dispatchSuccessRate(ctx *DispatchContext, c DispatchCandidate) float64 {
	if ctx == nil {
		return dispatchSuccessNeutral
	}
	if ctx.Stats != nil {
		if r, ok := ctx.Stats.SuccessRate[c.ChannelID]; ok {
			return clampSuccessRate(r)
		}
	}
	if ctx.App == nil {
		return dispatchSuccessNeutral
	}
	return ctx.App.dispatchChannelSuccessRate(c.ChannelID)
}

// clampSuccessRate 成功率收敛到 [0,1]。
func clampSuccessRate(r float64) float64 {
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

// dispatchChannelSuccessRate 近 200 条请求成功率（<10 样本用中性值）；表不可用返回中性值。
func (a *App) dispatchChannelSuccessRate(channelID int) float64 {
	if a == nil || a.DB == nil || channelID <= 0 {
		return dispatchSuccessNeutral
	}
	key := "disp:sr:" + Itoa(channelID)
	if a.l1 != nil {
		if v, ok := a.l1.get(key); ok {
			if f, ok := v.(float64); ok {
				return f
			}
		}
	}
	rows, err := a.DB.Query(
		"SELECT status FROM request_logs WHERE source_id = ? ORDER BY id DESC LIMIT 200", channelID)
	if err != nil {
		return dispatchSuccessNeutral
	}
	okCnt, total := 0, 0
	for _, r := range rows {
		st := intOf(r, "status")
		if st != 0 && st != 1 {
			continue
		}
		total++
		if st == 1 {
			okCnt++
		}
	}
	rate := dispatchSuccessNeutral
	if total >= dispatchSuccessMinSamples {
		rate = float64(okCnt) / float64(total)
	}
	if a.l1 != nil {
		a.l1.set(key, rate, 30*time.Second)
	}
	return rate
}
