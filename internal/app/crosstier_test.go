// 跨档倍率测试（2026-12-05 恢复倍率后重写）。
//
// ## 历史沿革（读这段才不会把断言改回去）
//
//	2026-12-04  倍率整体取消，基准是 users.level（只有 0/1 两级）。
//	            理由：同一模型免费用户 ×2.0、付费用户 ×1.0，是价格歧视。
//	            本文件当时被改成「恒不加价」的恒等断言。
//
//	2026-12-05  倍率恢复，**基准换成密钥生效档位**（ClientTierLevel）。
//	            倍率不再表达「你穷所以你贵」，而是「你调的这一档比你手上
//	            这一档贵」——用户可以买更高档位的包把它消掉，
//	            可购买的身份差异不是歧视（详见 crosstier.go 文件头）。
//
// 所以现在的断言是「跨档加价算得对」，而不是「恒不加价」。
package app

import "testing"

// TestCrossTierFactorMatrix 跨档倍率矩阵
//
// 基准是档位序号 0..3（不是 users.level）。矩阵是 4×4 的三角：
// 向下/同级调用恒 1.0，向上跨 n 档取 crossTierFactors[n]。
func TestCrossTierFactorMatrix(t *testing.T) {
	want := [][]float64{
		// tier: 0     1     2     3
		{1.0, 1.24, 1.24, 1.24}, // level 0（初级密钥）
		{1.0, 1.0, 1.24, 1.24},  // level 1（中级密钥）
		{1.0, 1.0, 1.0, 1.24},   // level 2（高级密钥）
		{1.0, 1.0, 1.0, 1.0},    // level 3（最高密钥）
	}
	for level := 0; level <= 3; level++ {
		for tier := 0; tier <= 3; tier++ {
			if got := CrossTierFactor(level, tier); got != want[level][tier] {
				t.Errorf("CrossTierFactor(level=%d, tier=%d) = %v，期望 %v",
					level, tier, got, want[level][tier])
			}
		}
	}
}

// TestCrossTierFactorDownwardFree 向下调用永不加价
//
// 最高档密钥调初级模型：本来就在权限内，不该因为「档位低」被加价，
// 也不该被减免。这是旧口径就有的规则，恢复倍率时不能丢。
func TestCrossTierFactorDownwardFree(t *testing.T) {
	for level := 1; level <= 3; level++ {
		for tier := 0; tier < level; tier++ {
			if got := CrossTierFactor(level, tier); got != 1.0 {
				t.Errorf("向下调用 CrossTierFactor(%d, %d) = %v，期望 1.0",
					level, tier, got)
			}
		}
	}
}

// TestCrossTierFactorOutOfRange 越界值回落，且方向安全
//
// 负值是脏数据（api_sources.tier 是 tinyint，理论上可能被写成负数）。
// 倍率直接乘在钱上：负值必须回落 1.0（原价），既不多收也不少收。
//
// 超上限（历史值 TierRelay=4、脏数据 99）夹到最后一档 1.24——
// 这是「跨了 3 档以上」，取最大倍率是刻意的：源档位越高越贵，
// 出现越界说明数据有问题，宁可多收也不该让它变成免费通行证。
func TestCrossTierFactorOutOfRange(t *testing.T) {
	cases := []struct {
		level, tier int
		want        float64
	}{
		{-1, 0, 1.0}, {-1, -1, 1.0}, {0, -1, 1.0}, {-5, 3, 1.0},
		{0, TierRelay, 1.24}, {0, 99, 1.24}, {3, 99, 1.24},
	}
	for _, c := range cases {
		if got := CrossTierFactor(c.level, c.tier); got != c.want {
			t.Errorf("CrossTierFactor(%d, %d) = %v，期望 %v",
				c.level, c.tier, got, c.want)
		}
	}
}

// TestCrossTierFactorTable 可读表：长度 4，首档「原价」，其余给出倍数
func TestCrossTierFactorTable(t *testing.T) {
	tbl := CrossTierFactorTable()
	if len(tbl) != 4 {
		t.Fatalf("倍率表长度 = %d，期望 4（档位仍为 4 档）", len(tbl))
	}
	if tbl[0]["label"] != "原价" {
		t.Errorf("span=0 文案 = %v，期望 原价", tbl[0]["label"])
	}
	wantFactor := []float64{1.0, 1.24, 1.24, 1.24}
	for i, row := range tbl {
		f, ok := row["factor"].(float64)
		if !ok || f != wantFactor[i] {
			t.Errorf("span=%v factor = %v，期望 %v", row["span"], row["factor"], wantFactor[i])
		}
	}
}

// TestCrossTierKeepsPayAsYouGoCheaperThanOfficial 跨档加价不得突破
// 「本站按量价仍低于官方价」的上限。基础价是官方八折，因此 F < 1.25；
// 1.24 只留 0.8% 的量差，改大前必须重新核算，不能只看收入。
func TestCrossTierKeepsPayAsYouGoCheaperThanOfficial(t *testing.T) {
	const baseRatio = 0.8
	for span, factor := range crossTierFactors {
		if got := baseRatio * factor; got >= 1.0 {
			t.Errorf("跨 %d 档后按量价为官方的 %.2f%%，必须 <100%%", span, got*100)
		}
	}
}

// TestClientTierLevel 倍率基准取自密钥生效档位
//
// 这是本次改造的核心：基准不再是 users.level（只有 0/1），
// 而是 EffectiveTierMask 收敛出的单档位 0..3。
func TestClientTierLevel(t *testing.T) {
	cases := []struct {
		mask int
		want int
	}{
		{1, 0},  // bit0 初级
		{2, 1},  // bit1 中级
		{4, 2},  // bit2 高级
		{8, 3},  // bit3 最高
		{15, 3}, // 全档位（超级密钥）→ 取最高，永不跨档
		{9, 3},  // 初级|最高（历史多档）→ 取最高
		{0, 0},  // 无权限 → 初级
	}
	for _, c := range cases {
		got := ClientTierLevel(&Client{EffectiveTierMask: c.mask})
		if got != c.want {
			t.Errorf("ClientTierLevel(mask=%d) = %d，期望 %d", c.mask, got, c.want)
		}
	}
	if got := ClientTierLevel(nil); got != 0 {
		t.Errorf("ClientTierLevel(nil) = %d，期望 0", got)
	}
}

// TestCombineCrossTierAndDiscount 折扣合并规则
//
// 倍率恢复后这条路径**真的会走到**了：余额通道下跨档调用
// 会同时套折扣与倍率。0.1 下限的作用是防止 DeductFree（系数 0）
// 把倍率彻底吃掉——那会让「越级加价」对发过免费包的用户完全失效。
func TestCombineCrossTierAndDiscount(t *testing.T) {
	cases := []struct {
		name     string
		discount float64
		cross    float64
		want     float64
	}{
		// 不跨档：折扣原样生效，含 0 = 完全不扣
		{"不跨档+免费额度包", 0, 1.0, 0},
		{"不跨档+半价", 0.5, 1.0, 0.5},
		{"不跨档+原价", 1.0, 1.0, 1.0},
		{"不跨档+等级折扣", 0.8, 1.0, 0.8},

		// 跨档：折扣先抬到 [0.1, 1.0] 再乘倍率
		{"跨1档+免费额度包", 0, 1.24, 0.124},
		{"跨3档+免费额度包", 0, 1.24, 0.124},
		{"跨3档+半价", 0.5, 1.24, 0.62},
		{"跨1档+折扣1.5（>1 压到原价）", 1.5, 1.24, 1.24},
	}
	for _, tc := range cases {
		got := combineCrossTierAndDiscount(tc.discount, tc.cross)
		if diff := got - tc.want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("%s: combine(%v, %v) = %v，期望 %v",
				tc.name, tc.discount, tc.cross, got, tc.want)
		}
	}
}

// TestCombineCrossTierFreeGrantNotFree 0.1 下限必须保住倍率
//
// 真实场景：管理员给初级密钥发一份 DeductFree 额度包（系数 0），
// 用户拿它去调最高档源。若没有下限，charged = 原价 × 0 × 1.24 = 0，
// 「越级要加价」这条规则就完全失效了。
func TestCombineCrossTierFreeGrantNotFree(t *testing.T) {
	for _, cross := range []float64{1.24} {
		got := combineCrossTierAndDiscount(0, cross)
		if got <= 0 {
			t.Errorf("跨档 %v 倍 + 免费额度包 = %v，期望 > 0（否则倍率失效）", cross, got)
		}
	}
}
