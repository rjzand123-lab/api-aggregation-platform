package app

import (
	"testing"
)

// TestPlanBilledTokensAnchorUnchanged 锚模型口径必须与原 TokenPlanTokens 逐 token 相同
//
// 合计池接入跨模型倍率（2026-12-07）后，锚模型仍必须走 1:1。
// 若这条挂了，说明倍率被错误地施加到了锚模型上，全部用户的额度都会变快或变慢。
func TestPlanBilledTokensAnchorUnchanged(t *testing.T) {
	u := Usage{Prompt: 1000000, Completion: 10000, Cached: 930000}
	old := TokenPlanTokens(u)
	for _, model := range []string{"", "deepseek-flash", "deepseek-v4-flash"} {
		got := planBilledTokens(u, nil, 0, model)
		if got != old {
			t.Fatalf("模型 %q 应走锚模型口径：old=%d got=%d", model, old, got)
		}
	}
}

// TestPlanBilledTokensExpensiveModelCostsMore 贵模型必须多扣
//
// 这条盯的是 2026-12-07 修掉的缺陷：合计池分支原来不传 model，
// 导致调 deepseek-v4-pro（贵 5 倍）与调 deepseek-flash 扣同一个数，
// 贵模型等于白送。
func TestPlanBilledTokensExpensiveModelCostsMore(t *testing.T) {
	a := newProductTestApp(t)
	u := Usage{Prompt: 1000000, Completion: 10000, Cached: 930000}
	flash := planBilledTokens(u, a, 0, "deepseek-flash")
	pro := planBilledTokens(u, a, 0, "deepseek-v4-pro")
	if flash <= 0 || pro <= 0 {
		t.Fatalf("扣减量不应为 0：flash=%d pro=%d", flash, pro)
	}
	if pro <= flash {
		t.Fatalf("贵模型必须多扣：flash=%d pro=%d（倍数 %.3f）",
			flash, pro, float64(pro)/float64(flash))
	}
}

// legacyTokenPlanTokens 旧口径的独立实现（冻结在这里当参照）
//
// 实现（billingchannel.go 的 TokenPlanTokens）已收敛到 billing_tokens.go，
// 这里照抄一份**故意的**：锚模型口径是 24 个在售包与全部历史包的额度标定
// 依据，必须能随时逐 token 对照，否则「合并三份实现」就会悄悄改掉口径。
//
// 注意它引用 tokenPlanCacheDivisor（现在是 1），所以与主实现的等价性
// 仍然成立；但「等价」这件事本身要由测试证明，不能让两处都引用同一个
// 常量就以为测过了——那样常量改错时两边一起错，测试照样绿。
// 缓存折扣的**数值**由 billingchannel_test.go 的 TestTokenPlanTokens 钉住。
func legacyTokenPlanTokens(u Usage) int64 {
	if u.Prompt <= 0 && u.Completion <= 0 && u.Cached <= 0 {
		return 0
	}
	cached := int64(u.Cached)
	if cached < 0 {
		cached = 0
	}
	uncached := int64(u.Prompt) - cached
	if uncached < 0 {
		uncached = 0
	}
	n := uncached + int64(u.Completion) + cached/tokenPlanCacheDivisor
	if n < 0 {
		return 0
	}
	return n
}
