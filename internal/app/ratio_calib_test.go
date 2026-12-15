// 换算系数自动校准的安全边界（2026-12-09）。
//
// 为什么要钉这些边界：Usable() 决定「这批历史数据能不能概括成一个常数，
// 用来改全站的裁剪量尺」。放宽一点，就是让脏数据（失败请求、极端内容构成）
// 去改全站判定，而且改完**没有任何报错**——只会表现为「请求莫名被裁」。
// 这些用例把每条边界的两侧都钉住。
package app

import "testing"

func TestRatioSampleUsable(t *testing.T) {
	base := RatioSample{
		SourceID: 1, Count: 30, Chars: 600000, Tokens: 200000,
		RecentChars: 300000, RecentTokens: 100000,
	}
	if !base.Usable() {
		t.Fatal("样本充足且稳定时应可用")
	}

	cases := []struct {
		name string
		mod  func(*RatioSample)
	}{
		{"样本条数不足", func(s *RatioSample) { s.Count = ratioMinSamples - 1 }},
		{"token 总量不足", func(s *RatioSample) { s.Tokens = ratioMinTokens - 1 }},
		{"比值过小（低于认可区间）", func(s *RatioSample) { s.Chars = 40000 }},
		{"比值过大（高于认可区间）", func(s *RatioSample) { s.Chars = 4200000 }},
		{"前后两半比值不一致", func(s *RatioSample) { s.RecentChars = 500000 }},
		{"token 为 0", func(s *RatioSample) { s.Tokens = 0 }},
		{"条数为 0", func(s *RatioSample) { s.Count = 0 }},
	}
	for _, c := range cases {
		s := base
		c.mod(&s)
		if s.Usable() {
			t.Fatalf("%s：不应可用（实测比值 %.3f）", c.name, s.Measured())
		}
	}
}

// TestRatioSampleBoundaryInclusive 边界值本身必须放行
//
// 样本数正好等于下限、token 正好等于下限时应可用——否则「刚好够」的源
// 永远学不到系数，而这类源恰恰是最常见的。
func TestRatioSampleBoundaryInclusive(t *testing.T) {
	s := RatioSample{
		SourceID: 1, Count: ratioMinSamples, Chars: ratioMinTokens * 3, Tokens: ratioMinTokens,
		RecentChars: ratioMinTokens * 3 / 2, RecentTokens: ratioMinTokens / 2,
	}
	if !s.Usable() {
		t.Fatalf("正好等于下限时应可用，实测比值 %.3f", s.Measured())
	}
}
