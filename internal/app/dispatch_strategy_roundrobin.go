// 调度轮询策略(100)：Redis INCR rr:ch:<id> 取模；Redis 不可用退化为进程内计数。
package app

import "sync"

type dispatchRRKey struct {
	app    *App
	anchor int
}

var (
	dispatchRRMu       sync.Mutex
	dispatchRRLocalMap = map[dispatchRRKey]int64{}
)

// applyRoundRobinStrategy order 100：按游标旋转候选顺序，实现确定性轮询。
//
// 游标键 rr:ch:<anchor>（anchor=候选最小渠道 id，稳定且多实例共享）；
// 手动指定时轮询不生效（§5.2 规则写死）。
func applyRoundRobinStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if len(cands) == 0 {
		return cands
	}
	if ctx != nil && ctx.Req.Manual != nil {
		return markOrder(cands, StrategyOrderRoundRobin, StrategyRoundRobin)
	}
	anchor := dispatchRRAnchor(cands)
	n := dispatchRRNext(ctx, anchor)
	start := int((n - 1) % int64(len(cands)))
	if start < 0 {
		start = 0
	}
	out := make([]DispatchCandidate, 0, len(cands))
	out = append(out, cands[start:]...)
	out = append(out, cands[:start]...)
	for i := range out {
		out[i].Score = 1 - float64(i)/float64(len(out))
	}
	return markOrder(out, StrategyOrderRoundRobin, StrategyRoundRobin)
}

// dispatchRRAnchor 轮询游标锚点：候选里最小的渠道 id（与候选顺序无关，结果稳定）。
func dispatchRRAnchor(cands []DispatchCandidate) int {
	anchor := 0
	for _, c := range cands {
		if c.ChannelID <= 0 {
			continue
		}
		if anchor == 0 || c.ChannelID < anchor {
			anchor = c.ChannelID
		}
	}
	return anchor
}

// dispatchRRNext 取下一个轮询序号（Redis 原子自增；不可用退化本地计数）。
func dispatchRRNext(ctx *DispatchContext, anchor int) int64 {
	var app *App
	if ctx != nil {
		app = ctx.App
	}
	if app != nil && app.Redis != nil {
		if v, err := app.Redis.DoPrefixed("INCR", "rr:ch:"+Itoa(anchor)); err == nil {
			if n, ok := v.(int64); ok && n > 0 {
				return n
			}
		}
	}
	dispatchRRMu.Lock()
	defer dispatchRRMu.Unlock()
	k := dispatchRRKey{app: app, anchor: anchor}
	dispatchRRLocalMap[k]++
	return dispatchRRLocalMap[k]
}
