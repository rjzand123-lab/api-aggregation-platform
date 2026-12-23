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

import (
	"math"
	"testing"
)

// TestCustomTokensMatchShelf 自定义包与货架预设包**同价同量**
//
// 这是整件事的核心不变式：用户拿 10 元买「中级额度包」，无论走预设卡
// 还是走自定义框，拿到的 token 必须一模一样。差一个 token 都要解释，
// 而解释不了——货架上明明写着那个数。
//
// ## 2026-12-08 换基准：按「每 10 元」而不是「标价 10 元」
//
// 四档现在卖不同价（9.8 / 12.74 / 15.68 / 19.60 起），
// 「10 元能买多少」对中高档已不是货架上的那个商品。
// 所以断言改成「同一档、同一金额，两条路结果相同」——
// 这才是真正的不变式，与标价怎么改无关。
func TestCustomTokensMatchShelf(t *testing.T) {
	// 每档取货架上真实存在的一个价位点（价格 × 跨档倍率），
	// 用它同时算预设额度与自定义额度，两者必须逐 token 相同。
	cases := []struct {
		mask  int
		price int // 分：货架该档的实际标价
	}{
		{1, 980},  // 初级包·9.80元
		{2, 1274}, // 中级包·12.74元
		{4, 1568}, // 高级包·15.68元
		{8, 1960}, // 最高包·19.60元
	}
	for _, c := range cases {
		// 预设包：售价 ÷ (基准 × 包倍率)
		base := PlanBaseUnit
		m := PlanTierMultiplierMap()[c.mask]
		want := int64(math.Round(float64(c.price) / 100 / (base * m) * 1e6))
		// 自定义包：同一笔钱走另一条路
		got := CustomTokensForPay(c.price, c.mask, SingleTierOf(c.mask), "")
		if got != want {
			t.Errorf("档位 %d 付 %d 分：自定义得 %d，预设应得 %d（两个入口不一致）",
				c.mask, c.price, got, want)
		}
	}
}

// TestCustomIgnoresUserTier 买包价格与用户档位无关（2026-12-08 核心断言）
//
// 需求方原话：「并不存在说什么用户等级越高，或者密钥可以得到的等级越高，
// 他购买的时候的价格就越低」。
//
// 旧口径下初级用户买最高档要付 ×2.0，同一个包凭账号身份收两个价；
// 而且包本身就带「最高档调用权」，跨档是他正在付钱买的东西，
// 系统却因为他「跨档」再收一次——同一件事收两次。
//
// 现在改成：任何用户档位买同一档，付同样的钱、拿同样的额度。
// 一旦有人把「按买家档位乘倍率」加回 CustomBaseFen，本测试立刻红。
func TestCustomIgnoresUserTier(t *testing.T) {
	for _, mask := range []int{1, 2, 4, 8} {
		var first int64
		for userTier := 0; userTier <= TierMax; userTier++ {
			got := CustomTokensForPay(1000, mask, userTier, "")
			if got <= 0 {
				t.Fatalf("档位 %d 用户 %d：算不出额度", mask, userTier)
			}
			if userTier == 0 {
				first = got
				continue
			}
			if got != first {
				t.Errorf("档位 %d：用户 %d 得 %d，用户 0 得 %d——买包价格不得随用户档位变化",
					mask, userTier, got, first)
			}
		}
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
	if _, ok := CustomQuoteByPay(CustomMinFen()-1, 1, 0, ""); ok {
		t.Error("低于下限应拒绝")
	}
	if _, ok := CustomQuoteByPay(CustomMaxFen()+1, 1, 0, ""); ok {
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
	// 2026-12-08：商品不再按档加价，跨档倍率恒为 1
	if q.CrossTierFactor != 1 {
		t.Errorf("买包的跨档倍率应为 1（商品不按档加价），实际 %v", q.CrossTierFactor)
	}
	// 跨档倍率为 1 时，基准价 = 实付
	if q.BaseFen != 1000 {
		t.Errorf("基准价应等于实付 1000 分，实际 %d", q.BaseFen)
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
