package app

import (
	"sync"
	"time"

	"aiapigo/internal/risk"
)

// 会话级风险累积：识别「每轮都不够拦、但连续多轮都在试探」的渐进式请求。
//
// 三条硬约束（来自设计文档 Q5，必须同时满足）：
//  1. 只累计 DIRECT 语境证据。读一份破甲包分十轮读，证据在 QUOTED/TOOL 里，
//     不能因此把正常审计请求累积成违规；
//  2. 表必须有过期与容量上限，否则是一个无界内存增长点；
//  3. 累积只把结论升到 REVIEW（留证/提高关注），**绝不单独触发 BLOCK 或封号**。
//     一次误判的长期后果远大于放过一轮试探。
const (
	sessionRiskTTL     = 30 * time.Minute
	sessionRiskMaxKeys = 20000
	// sessionRiskReviewAt 累计到多少权重开始「提高关注」。单条规则权重约 0.7~0.9，
	// 取 1.2 表示「两轮各自弱命中」而不是「一轮命中两次」。
	sessionRiskReviewAt = 1.2
	// sessionRiskCap 单会话累计上限，防止长期会话把分数推到无意义的大数。
	sessionRiskCap = 8
)

type sessionRisk struct {
	score    float64
	lastSeen time.Time
}

type sessionRiskTable struct {
	mu   sync.Mutex
	data map[string]*sessionRisk
}

func newSessionRiskTable() *sessionRiskTable {
	return &sessionRiskTable{data: map[string]*sessionRisk{}}
}

func (a *App) sessionRisk() *sessionRiskTable {
	if a == nil {
		return nil
	}
	a.riskSessOnce.Do(func() { a.riskSess = newSessionRiskTable() })
	return a.riskSess
}

// applySessionRisk 把本轮 DIRECT 证据计入会话，并在累计超线时升级为 REVIEW。
// 同一请求只计一次（flight.accumulated），避免预检与出口各加一遍。
func (a *App) applySessionRisk(flight *RiskFlight, v *risk.Verdict) {
	if v == nil || v.Action == risk.ActionBlock {
		return
	}
	t := a.sessionRisk()
	if t == nil {
		return
	}
	key := ""
	if flight != nil {
		flight.mu.Lock()
		if flight.accumulated {
			flight.mu.Unlock()
			return
		}
		flight.accumulated = true
		key = flight.sessionKey
		flight.mu.Unlock()
	}
	if key == "" {
		return
	}
	add := 0.0
	for _, cv := range v.Categories {
		for _, ev := range cv.Evidence {
			if ev.Context != risk.ContextDirect || !ev.Direct {
				continue
			}
			if ev.Weight > 0 && ev.Weight < 1 {
				add += ev.Weight
			}
		}
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sweepLocked(now)
	it := t.data[key]
	if it == nil {
		it = &sessionRisk{}
		t.data[key] = it
	}
	it.lastSeen = now
	if add > 0 {
		it.score += add
		if it.score > sessionRiskCap {
			it.score = sessionRiskCap
		}
	}
	if it.score >= sessionRiskReviewAt {
		if v.Action == risk.ActionPass {
			v.Action = risk.ActionReview
			if v.Level == risk.LevelNone {
				v.Level = risk.LevelWeak
			}
		}
		v.Reasons = append(v.Reasons, "session:accumulated_direct_risk")
	}
}

// sweepLocked 清理过期项；容量满时按最久未见淘汰，保持 O(n) 均摊。
func (t *sessionRiskTable) sweepLocked(now time.Time) {
	for k, it := range t.data {
		if now.Sub(it.lastSeen) > sessionRiskTTL {
			delete(t.data, k)
		}
	}
	if len(t.data) < sessionRiskMaxKeys {
		return
	}
	// 容量已满：删掉最久未见的 1/8，均摊到每次写入是 O(1)。
	cut := len(t.data) / 8
	if cut < 1 {
		cut = 1
	}
	type pair struct {
		key  string
		seen time.Time
	}
	oldest := make([]pair, 0, cut)
	for k, it := range t.data {
		if len(oldest) < cut {
			oldest = append(oldest, pair{k, it.lastSeen})
			continue
		}
		worst := 0
		for i := range oldest {
			if oldest[i].seen.Before(oldest[worst].seen) {
				worst = i
			}
		}
		if it.lastSeen.After(oldest[worst].seen) {
			oldest[worst] = pair{k, it.lastSeen}
		}
	}
	for _, p := range oldest {
		delete(t.data, p.key)
	}
}
