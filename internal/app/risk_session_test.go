package app

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"aiapigo/internal/risk"
)

// 并发下会话累积必须只加一次、且不因竞态丢更新或重复升级。
func TestSessionRiskConcurrentBounded(t *testing.T) {
	a := &App{}
	cfg := ModerationConfig{Level: ModLevelGlobal, SessionAccumulation: true}
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// 每个 goroutine 独立会话：才能断言「同一请求只计一次」。
			ctx := WithRiskRequest(context.Background(), testScope(cfg, 1), fmt.Sprintf("s-%d", i))
			f := ctx.Value(riskFlightKey{}).(*RiskFlight)
			v := &risk.Verdict{Action: risk.ActionPass, Categories: []risk.CategoryVerdict{{
				Evidence: []risk.Evidence{{Context: risk.ContextDirect, Direct: true, Weight: 0.7}},
			}}}
			a.applySessionRisk(f, v)
			// 同一请求再调一次不得重复加分
			a.applySessionRisk(f, v)
		}(i)
	}
	wg.Wait()
	tb := a.sessionRisk()
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if len(tb.data) == 0 {
		t.Fatal("应记录会话")
	}
	for k, it := range tb.data {
		if it.score > sessionRiskCap {
			t.Fatalf("%s 累计超过上限: %v", k, it.score)
		}
		if it.score > 0.7+1e-9 {
			t.Fatalf("%s 同一请求被重复计分: %v", k, it.score)
		}
	}
}

// 容量上限必须真正生效，且过期项会被清理。
func TestSessionRiskEvictsAndExpires(t *testing.T) {
	tb := newSessionRiskTable()
	now := time.Now()
	tb.mu.Lock()
	for i := 0; i < sessionRiskMaxKeys; i++ {
		tb.data[fmt.Sprintf("k-%d", i)] = &sessionRisk{lastSeen: now}
	}
	tb.sweepLocked(now)
	n := len(tb.data)
	tb.mu.Unlock()
	if n >= sessionRiskMaxKeys {
		t.Fatalf("容量满时必须淘汰，got %d", n)
	}

	// 全部过期后应清空
	tb.mu.Lock()
	for k := range tb.data {
		tb.data[k].lastSeen = now.Add(-2 * sessionRiskTTL)
	}
	tb.sweepLocked(now)
	left := len(tb.data)
	tb.mu.Unlock()
	if left != 0 {
		t.Fatalf("过期项必须被清理，left=%d", left)
	}
}
