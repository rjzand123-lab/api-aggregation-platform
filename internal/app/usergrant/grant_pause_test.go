// 输出防护的阈值判定与恢复语义（2026-12-07）。
//
// 这组用例只测**纯计算**（Grant.OutputGuard），不连库：
// 阈值是产品口径，改它必须经过需求方，测试要把边界钉死；
// 而落库那部分（guardPause / ResumeBatch）依赖事务与列，
// 由 store_consume_out_test.go 用真库覆盖。
package usergrant

import (
	"testing"
	"time"
)

// pauseTestNow 固定的判定时刻（避免用例随系统时间漂移）
func pauseTestNow() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }

// TestOutputGuardThresholds 0.7% 可疑、1% 暂停的边界
//
// 边界必须精确到 token：额度 1,000,000 时可疑线是 7,000、暂停线是 10,000。
//
// 2026-12-08 可疑线由 0.6%（6,000）改为 0.7%（7,000）。改的是产品口径，
// 不是修 bug：需求方要求可疑线贴着暂停线，让「暂停那一刻」前后的调用
// 载荷都已在盘上（见 grant_pause.go 的 SuspiciousOutPermille 注释）。
// 差一个 token 就报红，是因为这两个数直接决定「用户会不会被挡在门外」——
// 用「差不多」的断言，等于把口径交给浮点误差决定。
func TestOutputGuardThresholds(t *testing.T) {
	const limit = 1_000_000
	cases := []struct {
		name    string
		out     int64
		suspici bool
		paused  bool
	}{
		{"零输出", 0, false, false},
		{"远低于可疑线", 6_999, false, false},
		{"刚好到可疑线", 7_000, true, false},
		{"可疑与暂停之间", 9_999, true, false},
		{"刚好到暂停线", 10_000, true, true},
		{"超过暂停线", 50_000, true, true},
	}
	for _, c := range cases {
		g := &Grant{TokenLimit: limit, TokenUsedOut: c.out}
		gotOut, gotS, gotP := g.OutputGuard()
		if gotOut != c.out {
			t.Errorf("%s：out 应为 %d，实际 %d", c.name, c.out, gotOut)
		}
		if gotS != c.suspici {
			t.Errorf("%s：可疑判定应为 %v，实际 %v", c.name, c.suspici, gotS)
		}
		if gotP != c.paused {
			t.Errorf("%s：暂停判定应为 %v，实际 %v", c.name, c.paused, gotP)
		}
	}
}

// TestOutputGuardUsesPauseBase 恢复之后只算基线之后的输出
//
// 这是「点了恢复一刷新又暂停了」那个缺陷的回归用例：恢复把基线抬到
// 当前已用输出，于是同一个用户不会立刻再次越线。
func TestOutputGuardUsesPauseBase(t *testing.T) {
	g := &Grant{TokenLimit: 1_000_000, TokenUsedOut: 12_000, PauseBaseOut: 12_000}
	if out, _, paused := g.OutputGuard(); out != 0 || paused {
		t.Fatalf("恢复后应立即回到零基线，实际 out=%d paused=%v", out, paused)
	}
	// 再跑 10,000 输出才重新到暂停线
	g.TokenUsedOut += 10_000
	if _, _, paused := g.OutputGuard(); !paused {
		t.Fatal("恢复后重新累计到 1% 应再次暂停")
	}
}

// TestOutputGuardNoLimitNeverTriggers 不限量包不参与防护
//
// 分母是「本份额度」，额度为 0（不限量）时没有分母，规则自动不生效。
// 若不这么判，除法/乘法会把 0 当成「任何输出都越线」，把不限量包全停掉。
func TestOutputGuardNoLimitNeverTriggers(t *testing.T) {
	g := &Grant{TokenLimit: 0, TokenUsedOut: 9_999_999}
	if out, s, p := g.OutputGuard(); out != 0 || s || p {
		t.Fatalf("不限量包不应触发防护，实际 out=%d suspicious=%v paused=%v", out, s, p)
	}
}

// TestOutputGuardAlreadyPausedStaysPaused 已暂停的包即使清空输出也仍是暂停态
//
// 暂停是状态位，不是纯计算结果：管理员恢复之前，即便输出基线被调过，
// 也不该因为「算出来没越线」而悄悄自动解冻——那等于防护可以靠改数据绕过。
func TestOutputGuardAlreadyPausedStaysPaused(t *testing.T) {
	g := &Grant{TokenLimit: 1_000_000, TokenUsedOut: 0, Paused: true}
	if _, _, paused := g.OutputGuard(); !paused {
		t.Fatal("Paused 状态位必须优先于阈值计算")
	}
}

// TestActiveExcludesPaused 被暂停的批次不参与有效集合
//
// 这是「暂停 = 不参与扣减、也不贡献档位」的唯一实现点。
// 若忘了这一条，包会继续被扣，而用户那边已经被门挡住——
// 表现为「额度还在掉，但我一个请求都发不出去」。
func TestActiveExcludesPaused(t *testing.T) {
	gs := NewGrantSet([]*Grant{
		{ID: 1, TierMask: 1, TokenLimit: 1000, TokenUsed: 0, Enabled: true},
		{ID: 2, TierMask: 2, TokenLimit: 1000, TokenUsed: 0, Enabled: true, Paused: true},
	})
	act := gs.Active(pauseTestNow())
	if len(act) != 1 || act[0].ID != 1 {
		t.Fatalf("Active 应只留未被暂停的批次，实际 %+v", act)
	}
	// 档位并集不能包含被暂停的那一份
	if mask := gs.TierMask(pauseTestNow()); mask != 1 {
		t.Fatalf("被暂停批次的档位不应参与并集，实际 %d", mask)
	}
}
