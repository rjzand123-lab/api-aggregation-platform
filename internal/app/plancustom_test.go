// 自定义额度包的定价回归测试（2026-12-08）。
//
// ## 这份测试防的是什么
//
// 自定义包是「用户自己填金额或额度」，它的价格**没有任何商品行兜底**：
// 公式算错一个数，用户就会按错的价买走额度，而且事后对账只能靠人工
// 反推。三个失败面都不会报错：
//
//	① 与预设包口径不一致 → 低等级用户绕到自定义入口，用一半的钱买同样额度
//	② 正反算不互逆        → 页面写「付 10 元得 A」，下单后入库是 B
//	③ 跨档倍率漏乘        → 直接少收钱（这是最贵的一种）
//
// 所以这里钉三类断言：与货架逐条一致、正反算互逆、跨档等价。
package app

import "testing"

// TestCustomTokensMatchShelf 自定义包与货架预设包**同价同量**
//
// 这是整件事的核心不变式：用户拿 10 元买「中级额度包」，无论走预设卡
// 还是走自定义框，拿到的 token 必须一模一样。差一个 token 都要解释，
// 而解释不了——货架上明明写着那个数。
func TestCustomTokensMatchShelf(t *testing.T) {
	cases := []struct {
		mask  int
		tokens int64
	}{
		{1, 110595001}, // 初级包·10元
		{2, 93580386},  // 中级包·10元
		{4, 76034063},  // 高级包·10元
		{8, 67585834},  // 最高包·10元
	}
	for _, c := range cases {
		// 用户档位 = 商品档位（同级购买，不加价），1000 分 = 10 元
		got := CustomTokensForPay(1000, c.mask, SingleTierOf(c.mask), "")
		if got != c.tokens {
			t.Errorf("档位 %d：自定义 10 元应得 %d，实际 %d（与货架不一致）",
				c.mask, c.tokens, got)
		}
	}
}

// TestCustomCrossTierEquivalence 跨档加价后，单位价格与预设包完全一致
//
// 预设包的做法是「token_limit 按商品档位算、价格乘跨档倍率」；自定义包
// 的做法是「金额先除跨档倍率再算额度」。两条路必须通向同一个单价，
// 否则低等级用户只要换个入口就能绕开加价。
//
// 断言方式：初级用户买最高档，付 10 元拿到的额度，必须正好等于
// 「预设最高包额度 ÷ 2」（因为他付的是预设价的一半）。
func TestCustomCrossTierEquivalence(t *testing.T) {
	const presetTokens = int64(67585834) // 最高包·10元 的 token_limit
	got := CustomTokensForPay(1000, 8, 0, "")  // 初级用户（档位 0）买最高档，付 10 元
	// 预设价是 20 元（10 × 2.0），自定义只付 10 元 → 额度应为一半
	want := presetTokens / 2
	// 允许 1 个 token 的取整误差（两边各自 ROUND 一次）
	if got < want-1 || got > want+1 {
		t.Fatalf("初级用户买最高档付 10 元应得约 %d，实际 %d", want, got)
	}
	// 反向核对：如果没乘跨档倍率，会得到 67,585,834（整整多一倍）
	if got == presetTokens {
		t.Fatal("跨档倍率没有生效——低等级用户可以绕过加价买包")
	}
}

// TestCustomRoundTrip 金额 → 额度 → 金额 必须闭合
//
// 用户填 100 元看到「可得 X token」，再切到「按额度」填 X，必须回到
// 100 元附近。不闭合的表现是「同一份东西，两个方向问出两个价」，
// 用户会挑便宜的那个下单，而我们无法说哪个才是对的。
func TestCustomRoundTrip(t *testing.T) {
	for _, mask := range []int{1, 2, 4, 8} {
		for _, userTier := range []int{0, 1, 2, 3} {
			for _, fen := range []int{1000, 5000, 10000, 30000} {
				tokens := CustomTokensForPay(fen, mask, userTier, "")
				if tokens <= 0 {
					t.Fatalf("档位 %d/用户 %d/%d 分：算不出额度", mask, userTier, fen)
				}
				back, ok := CustomPayForTokens(tokens, mask, userTier, "")
				if !ok {
					t.Fatalf("档位 %d/用户 %d：反算金额失败", mask, userTier)
				}
				// 两次取整各最多 1 分误差，合计允许 2 分
				if back < fen-2 || back > fen+2 {
					t.Errorf("档位 %d 用户 %d：%d 分 → %d token → %d 分（不闭合）",
						mask, userTier, fen, tokens, back)
				}
			}
		}
	}
}

// TestCustomRejectsBadInput 非法入参一律返回 0 / false
//
// 这些分支的共同危险是「返回了一个看起来合法的数」：
// token_limit=0 在系统里的语义是**不限量**，把它当结果发出去等于白送。
func TestCustomRejectsBadInput(t *testing.T) {
	if CustomTokensForPay(0, 1, 0, "") != 0 {
		t.Error("金额为 0 应返回 0")
	}
	if CustomTokensForPay(1000, 3, 0, "") != 0 {
		t.Error("组合掩码 3 不是四档之一，应拒绝")
	}
	if CustomTokensForPay(1000, 0, 0, "") != 0 {
		t.Error("档位 0（不挂档位）应拒绝")
	}
	if _, ok := CustomPayForTokens(0, 1, 0, ""); ok {
		t.Error("额度为 0 应返回 false")
	}
	if _, ok := CustomPayForTokens(1000, 16, 0, ""); ok {
		t.Error("档位 16 不存在，应拒绝")
	}
	// 金额超出上下限
	if _, ok := CustomQuoteByPay(CustomMinFen-1, 1, 0, ""); ok {
		t.Error("低于下限应拒绝")
	}
	if _, ok := CustomQuoteByPay(CustomMaxFen+1, 1, 0, ""); ok {
		t.Error("高于上限应拒绝")
	}
}

// TestCustomQuoteFieldsConsistent 报价里的每个数必须互相对得上
//
// 页面会把 TierMultiplier 与 CrossTierFactor 直接显示给用户
//（「按 ×2 计价」），显示错了比不显示更糟——用户会按错的口径去算。
func TestCustomQuoteFieldsConsistent(t *testing.T) {
	q, ok := CustomQuoteByPay(1000, 8, 0, "") // 初级用户买最高档，10 元
	if !ok {
		t.Fatal("报价失败")
	}
	if q.TierMultiplier != PlanTierMultiplierMap()[8] {
		t.Errorf("档位倍率应为 %v，实际 %v", PlanTierMultiplierMap()[8], q.TierMultiplier)
	}
	if q.CrossTierFactor != 2.0 {
		t.Errorf("初级买最高档跨档倍率应为 2.0，实际 %v", q.CrossTierFactor)
	}
	// 基准价 = 实付 ÷ 跨档倍率 = 1000 ÷ 2 = 500 分
	if q.BaseFen != 500 {
		t.Errorf("基准价应为 500 分，实际 %d", q.BaseFen)
	}
	// 额度必须与正算一致
	if q.Tokens != CustomTokensForPay(1000, 8, 0, "") {
		t.Errorf("报价额度与正算不一致：%d vs %d", q.Tokens, CustomTokensForPay(1000, 8, 0, ""))
	}
}

// TestCustomByTokensRoundsUp 按额度下单时金额向上取整（不少给 token）
//
// 用户要 1 个「不能整除」的额度时，金额只能多收一点。向下取整会让
// 用户付了钱却拿到更少的额度——那是能被他算出来的少给。
func TestCustomByTokensRoundsUp(t *testing.T) {
	const tokens = int64(10000001) // 刻意取一个不整齐的数
	pay, ok := CustomPayForTokens(tokens, 1, 0, "")
	if !ok {
		t.Fatal("反算失败")
	}
	got := CustomTokensForPay(pay, 1, 0, "")
	if got < tokens {
		t.Fatalf("付 %d 分应至少拿到 %d token，实际 %d（少给了）", pay, tokens, got)
	}
}
