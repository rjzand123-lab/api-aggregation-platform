// 跨模型分项倍率的测试（2026-12-06）。
//
// 倍率直接乘在用户额度上，算错就是资损或客诉，所以钉住三条不变式：
//
//	① 锚模型恒 1:1 —— 挂牌价被改成任何值都不动（它是体系地基）
//	② 非锚模型 = 挂牌价 ÷ Plan 分项售价，且三个字段不能搞反
//	③ 读不到价 / 单项没配价 → 1:1，绝不猜倍率
//
// 用真库断言而不是 mock：被测的就是「从 price_rules 现算」这件事，
// mock 掉数据库等于把被测对象删掉。连不上库由 newProductTestApp 跳过。
package app

import "testing"

// TestCrossModelMultiplierAnchorAlwaysOne 锚模型不参与除法
//
// 给 deepseek-flash 插一行极高价再断言 1:1：如果实现改成「先读价再算」，
// 这里会得到 198/38/113 之类的荒唐倍率。锚模型倍率漂移会让所有存量包
// 的额度一次性失真，属于最不可接受的回归。
func TestCrossModelMultiplierAnchorAlwaysOne(t *testing.T) {
	a := newProductTestApp(t)
	// 用测试专用 source_id 让插入行**确实可命中**：库里已有 source_id=NULL
	// 的 deepseek-flash 行，同 score 时按 id ASC 会选中既有那行，插 NULL 行
	// 永远不生效（第一版测试就踩了这个坑）。按源配的行 score 更高，必命中。
	const testSrc = 990001
	_, id, err := a.DB.Exec(
		`INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark)
		 VALUES (?, ?, 99, 999, 9.9, 1, '__test_anchor_never_used')`, testSrc, canonFlash)
	if err != nil {
		t.Fatalf("插入锚模型测试规则失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM price_rules WHERE id = ?", id) })

	// 先确认这行确实被读到（否则本用例测的是「库里本来就没价」，没有意义）
	if pr := a.priceRuleNoCache(testSrc, canonFlash); pr == nil || pr.Input != 99 {
		t.Fatalf("测试规则没生效（读到 %v），本用例失去意义", pr)
	}
	hit, miss, out := CrossModelMultiplier(a, testSrc, canonFlash)
	if hit != 1 || miss != 1 || out != 1 {
		t.Fatalf("锚模型倍率 = %v/%v/%v，期望 1/1/1——锚模型不得参与除法", hit, miss, out)
	}
}

// TestCrossModelMultiplierProRates 非锚模型按挂牌价折算（字段不能搞反）
//
// 用 docs/token-plan/跨模型折算规则.md 第二节的 v4-pro 那一行：
// 挂牌 0.30 / 9.00 / 27.00 → 命中 6.00、未命中 3.46、输出 3.07。
//
// 字段对应关系是本用例的核心：cached→hit、input→miss、output→out。
// 搞反的话 miss 会变成 0.115、hit 变成 180，倍率整体错两个数量级。
func TestCrossModelMultiplierProRates(t *testing.T) {
	a := newProductTestApp(t)
	const model = "deepseek-v4-pro-testonly"
	// 不带峰谷列（NULL）→ HasOffpeak=false → priceRuleNoCache 不加权，
	// 断言的就是插入的挂牌价本身，不受时段影响。
	_, id, err := a.DB.Exec(
		`INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark)
		 VALUES (NULL, ?, 9.00, 27.00, 0.30, 1, '__test_cross_multiplier')`, model)
	if err != nil {
		t.Fatalf("插入测试规则失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM price_rules WHERE id = ?", id) })

	hit, miss, out := CrossModelMultiplier(a, 0, model)
	// 2026-12-07 口径修正：分母改为锚模型的**峰谷加权**挂牌价。
	//
	// 分子（priceRuleNoCache）本来就是加权价，分母若是纯峰价，锚模型自己
	// 算出来是 0.703 而不是 1，所有其他模型倍率会整体偏大 1.42 倍。
	//
	// 2026-12-16 锚模型改回官方原价（0.04 / 2.00 / 8.00，谷时 0.02 / 1.00 / 4.00），
	// 峰时占比 79.17%，加权分母：
	//   命中 0.024167 / 未命中 1.208333 / 输出 4.833333
	// 所以期望值 = 该模型价 ÷ 锚模型加权价：
	//   命中 0.30/0.024167 = 12.4138
	//   未命中 9.00/1.208333 = 7.4483
	//   输出 27.00/4.833333 = 5.5862
	//
	// 这三个数比锚价改回原价前整体低 20%：锚模型分母涨了 25%，
	// 而分子（该模型挂牌价）未变，相对倍率自然下降。
	if got := roundTo(hit, 2); got != 12.41 {
		t.Errorf("命中倍率 = %v（2 位 %v），期望 12.41 = 0.30/0.024167", hit, got)
	}
	if got := roundTo(miss, 2); got != 7.45 {
		t.Errorf("未命中倍率 = %v（2 位 %v），期望 7.45 = 9.00/1.208333", miss, got)
	}
	if got := roundTo(out, 2); got != 5.59 {
		t.Errorf("输出倍率 = %v（2 位 %v），期望 5.59 = 27.00/4.833333", out, got)
	}
	// 同时钉住精度：4 位舍入后应恰好是这几个值（防止有人改成 2 位或不舍入）
	if hit != 12.4138 || miss != 7.4483 || out != 5.5862 {
		t.Errorf("4 位精度倍率 = %v/%v/%v，期望 12.4138/7.4483/5.5862", hit, miss, out)
	}
}

// TestCrossModelMultiplierNoPriceIsOne 读不到价一律 1:1
//
// 两种「读不到」都要覆盖：
//
//	App/DB 不可用（a 为 nil）→ priceRuleNoCache 直接返回 nil
//	行存在但三项价全 0      → 那是 price_rules 的列默认值，等价于没配价
//
// 后者尤其重要：若照算，0/2.60 = 0 会让该分项**永不扣额度**（无限白送）。
func TestCrossModelMultiplierNoPriceIsOne(t *testing.T) {
	hit, miss, out := CrossModelMultiplier(nil, 0, "glm-5.3-flash")
	if hit != 1 || miss != 1 || out != 1 {
		t.Fatalf("App 不可用时倍率 = %v/%v/%v，期望 1/1/1", hit, miss, out)
	}

	a := newProductTestApp(t)
	const model = "zero-priced-model-testonly"
	_, id, err := a.DB.Exec(
		`INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark)
		 VALUES (NULL, ?, 0, 0, 0, 1, '__test_zero_price')`, model)
	if err != nil {
		t.Fatalf("插入零价规则失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM price_rules WHERE id = ?", id) })

	hit, miss, out = CrossModelMultiplier(a, 0, model)
	if hit != 1 || miss != 1 || out != 1 {
		t.Fatalf("零价规则倍率 = %v/%v/%v，期望 1/1/1——0 会让分项永不扣额度", hit, miss, out)
	}
}

// TestCrossModelMultiplierAliasOfAnchorIsOne 锚模型的**别名**必须同样 1:1
//
// ## 为什么这条必须存在（2026-12-06 主代理审查补）
//
// 第一版实现用严格相等判锚模型，于是同一个上游模型（库里同一份挂牌价）
// 换个别名额度消耗速度差一倍：
//
//	deepseek-flash     → 1:1
//	deepseek-v4-flash  → 0.51/0.49/0.58
//
// 用户不可能理解这种差异。这里把 BillingModelCanonical 归并到 canonFlash
// 的别名逐个钉住：只要归并结果还是 deepseek-flash，就必须是 1:1。
func TestCrossModelMultiplierAliasOfAnchorIsOne(t *testing.T) {
	a := newProductTestApp(t)
	aliases := []string{
		"deepseek-flash",
		"deepseek-v4-flash",
		"deepseek-v4.1-flash-1017",
		"deepseek-v4.1-flash-sg",
		"DeepSeek-V4.1-Flash",
		"deepseek-ai/DeepSeek-V4.1-Flash-1017",
		"deepseek-ai/DeepSeek-V4-Flash-0731",
	}
	for _, m := range aliases {
		// 先确认归并规则本身没变，否则本用例测的不是锚模型特判
		if BillingModelCanonical(m) != canonFlash {
			t.Errorf("%q 未被归并到 %q，本用例前提失效", m, canonFlash)
			continue
		}
		hit, miss, out := CrossModelMultiplier(a, 0, m)
		if hit != 1 || miss != 1 || out != 1 {
			t.Errorf("%q 倍率 = %v/%v/%v，期望 1/1/1——别名与锚模型是同一模型同一份价",
				m, hit, miss, out)
		}
	}
}

// TestCrossModelMultiplierProAliasNotOne 锚模型的判定不能把 pro 一起吃掉
//
// 与上一条互补：归并到 canonPro 的模型必须照常折算。若有人把特判写成
// 「前缀匹配 deepseek-」或「归并结果以 deepseek-flash 开头」，pro 会被
// 误判成锚模型 → 高价模型按 1:1 扣，是直接资损。
func TestCrossModelMultiplierProAliasNotOne(t *testing.T) {
	a := newProductTestApp(t)
	const model = "deepseek-v4-pro-alias-testonly"
	if BillingModelCanonical(model) != canonPro {
		t.Fatalf("%q 未被归并到 %q，本用例前提失效", model, canonPro)
	}
	// pro 的挂牌价（与文档第二节一致）：input 9.00 / cached 0.30 / output 27.00
	_, id, err := a.DB.Exec(
		`INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark)
		 VALUES (NULL, ?, 9.00, 27.00, 0.30, 1, '__test_pro_alias')`, model)
	if err != nil {
		t.Fatalf("插入测试规则失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM price_rules WHERE id = ?", id) })

	hit, miss, out := CrossModelMultiplier(a, 0, model)
	// 分母为锚模型加权价（2026-12-16 锚模型改回官方原价 2.00/8.00/0.04）：
	// 0.30/0.024167 = 12.41、9.00/1.208333 = 7.45、27.00/4.833333 = 5.59
	if roundTo(hit, 2) != 12.41 || roundTo(miss, 2) != 7.45 || roundTo(out, 2) != 5.59 {
		t.Fatalf("pro 别名倍率 = %v/%v/%v，期望 12.41/7.45/5.59——高价模型不得被锚模型特判吃掉",
			hit, miss, out)
	}
}
