// 退款折算的回归测试（2026-12-07）。
//
// 这些断言就是产品确认的三档口径，金额一律**断言到分**：
//
//	完全未使用 → 全额可退
//	用了一半   → 只退未消耗那一半
//	已用完     → 一分不退
//
// 不连数据库：被测函数是纯函数（refund_calc.go），输入是批次结构体。
// 一旦有人「顺手」把舍入改成截断，或用元做中间量，这里的金额会立刻偏离。
package app

import (
	"testing"

	"aiapigo/internal/app/usergrant"
)

// totalPoolBatch 构造一份「合计池」额度包批次（三项全 0 = 历史/单列口径）
func totalPoolBatch(limit, used int64) *usergrant.Grant {
	return &usergrant.Grant{TokenLimit: limit, TokenUsed: used, Enabled: true}
}

// TestRefundConsumedFenUnused 完全未使用 → 全额可退
func TestRefundConsumedFenUnused(t *testing.T) {
	const paid = 10000 // ¥100
	consumed, ppm, ok := RefundConsumedFen(paid, totalPoolBatch(10_000_000, 0))
	if !ok {
		t.Fatal("未使用的批次应当能算出金额")
	}
	if consumed != 0 {
		t.Errorf("未使用：已消耗 = %d 分，期望 0", consumed)
	}
	if ppm != 0 {
		t.Errorf("未使用：已用比例 = %d ppm，期望 0", ppm)
	}
	refundable, _, _, ok2 := RefundRefundableFen(paid, 0, totalPoolBatch(10_000_000, 0))
	if !ok2 || refundable != paid {
		t.Errorf("未使用：可退 = %d 分，期望 %d（全额）", refundable, paid)
	}
}

// TestRefundConsumedFenHalf 用了一半 → 只退未消耗的一半
func TestRefundConsumedFenHalf(t *testing.T) {
	const paid = 10000
	b := totalPoolBatch(10_000_000, 5_000_000)
	consumed, ppm, ok := RefundConsumedFen(paid, b)
	if !ok {
		t.Fatal("用了一半的批次应当能算出金额")
	}
	if consumed != 5000 {
		t.Errorf("用一半：已消耗 = %d 分，期望 5000", consumed)
	}
	if ppm != 500000 {
		t.Errorf("用一半：已用比例 = %d ppm，期望 500000", ppm)
	}
	refundable, _, _, _ := RefundRefundableFen(paid, 0, b)
	if refundable != 5000 {
		t.Errorf("用一半：可退 = %d 分，期望 5000", refundable)
	}
}

// TestRefundConsumedFenExhausted 已用完 → 一分不退
func TestRefundConsumedFenExhausted(t *testing.T) {
	const paid = 10000
	b := totalPoolBatch(10_000_000, 10_000_000)
	consumed, ppm, ok := RefundConsumedFen(paid, b)
	if !ok {
		t.Fatal("用完的批次仍要能算出金额（结论是 0 可退，不是算不出来）")
	}
	if consumed != paid {
		t.Errorf("用完：已消耗 = %d 分，期望 %d（全额消耗）", consumed, paid)
	}
	if ppm != 1000000 {
		t.Errorf("用完：已用比例 = %d ppm，期望 1000000", ppm)
	}
	refundable, _, _, _ := RefundRefundableFen(paid, 0, b)
	if refundable != 0 {
		t.Errorf("用完：可退 = %d 分，期望 0", refundable)
	}
}

// TestRefundConsumedFenRoundsToFen 三分之一用量必须四舍五入到分，不能截断
//
// 999 分的实付、用掉 1/3 → 333.0 分；再取 1000 分付款、用掉 1/3 →
// 333.33 分，四舍五入 333 分（截断也是 333，所以另取一个「该进位」的样例）。
func TestRefundConsumedFenRoundsToFen(t *testing.T) {
	cases := []struct {
		name     string
		paid     int
		limit    int64
		used     int64
		wantCost int
	}{
		{"三分之一向下", 1000, 3_000_000, 1_000_000, 333},
		{"三分之二向上进位", 1000, 3_000_000, 2_000_000, 667},
		{"小金额一枚铜板", 1, 2_000_000, 1_000_000, 1}, // 0.5 分 → 四舍五入 1
	}
	for _, c := range cases {
		got, _, ok := RefundConsumedFen(c.paid, totalPoolBatch(c.limit, c.used))
		if !ok {
			t.Fatalf("%s：应当能算出金额", c.name)
		}
		if got != c.wantCost {
			t.Errorf("%s：已消耗 = %d 分，期望 %d", c.name, got, c.wantCost)
		}
	}
}

// TestRefundConsumedFenPartsBatch 分项包按金额加权折算
//
// 基准成色（93/6/1）下 EquivalentTokens(三项) 恰好等于三项之和，
// 所以「用一半」就是每一项各用一半 —— 这一条同时钉住了
// 「分项包不能按 token 个数求和」这个口径（按个数算会得到同样的 50%，
// 但换成输出占多数的画像时两者会差几倍，见 usergrant/grant_parts.go）。
func TestRefundConsumedFenPartsBatch(t *testing.T) {
	b := &usergrant.Grant{
		TokenLimitHit:  930_000,
		TokenLimitMiss: 60_000,
		TokenLimitOut:  10_000,
		TokenUsedHit:   465_000,
		TokenUsedMiss:  30_000,
		TokenUsedOut:   5_000,
	}
	if !b.HasParts() {
		t.Fatal("三项额度非 0 应当判为分项包")
	}
	consumed, ppm, ok := RefundConsumedFen(20000, b)
	if !ok {
		t.Fatal("分项包应当能算出金额")
	}
	if consumed != 10000 {
		t.Errorf("分项包用一半：已消耗 = %d 分，期望 10000", consumed)
	}
	if ppm != 500000 {
		t.Errorf("分项包用一半：已用比例 = %d ppm，期望 500000", ppm)
	}
}

// TestRefundConsumedFenDirtyData 脏数据必须「算不出来」或「按用完处理」，绝不倒赚
func TestRefundConsumedFenDirtyData(t *testing.T) {
	// token_limit = 0：旧口径里意味着「不限量」，当分母会得到 Inf → 垃圾 int
	if _, _, ok := RefundConsumedFen(10000, totalPoolBatch(0, 0)); ok {
		t.Error("token_limit=0 必须判为算不出来（转人工），不能拿 0 当分母")
	}
	// 已用 > 上限：按用完处理（方向是少退，不是多退）
	consumed, _, ok := RefundConsumedFen(10000, totalPoolBatch(1_000_000, 9_000_000))
	if !ok || consumed != 10000 {
		t.Errorf("已用超上限：已消耗 = %d 分（ok=%v），期望 10000（全额消耗）", consumed, ok)
	}
	// 负数脏数据：按 0 用量处理
	consumed, _, ok = RefundConsumedFen(10000, totalPoolBatch(1_000_000, -500))
	if !ok || consumed != 0 {
		t.Errorf("已用为负：已消耗 = %d 分（ok=%v），期望 0", consumed, ok)
	}
	// 实付 <= 0：没有可退的钱
	if _, _, ok := RefundConsumedFen(0, totalPoolBatch(1_000_000, 0)); ok {
		t.Error("实付为 0 时不应算出退款金额")
	}
	// 没有批次：算不出来（转人工核定），不是「全额退」
	if _, _, ok := RefundConsumedFen(10000, nil); ok {
		t.Error("没有批次时必须判为算不出来")
	}
}

// TestRefundRefundableFenRequestCap 申请金额只能收窄上限，不能放大
func TestRefundRefundableFenRequestCap(t *testing.T) {
	b := totalPoolBatch(10_000_000, 5_000_000) // 可退 5000
	if got, _, _, _ := RefundRefundableFen(10000, 3000, b); got != 3000 {
		t.Errorf("申请 3000 分：可退 = %d，期望 3000", got)
	}
	if got, _, _, _ := RefundRefundableFen(10000, 0, b); got != 5000 {
		t.Errorf("不填申请金额：可退 = %d，期望 5000（全额可退）", got)
	}
	// 申请金额比可退金额大：可退金额仍是 5000（调用方据此拒绝，见 refund_apply.go）
	if got, _, _, _ := RefundRefundableFen(10000, 9000, b); got != 5000 {
		t.Errorf("申请超过可退：可退 = %d，期望仍为 5000", got)
	}
}

// TestRefundIdemKey 幂等键形状固定（改了就等于换了一套并发保护）
func TestRefundIdemKey(t *testing.T) {
	if got := refundIdemKey("YQ20261207120000AB", 0); got != "refund:YQ20261207120000AB#0" {
		t.Errorf("幂等键 = %q", got)
	}
	if got := refundIdemKey("YQ1", 3); got != "refund:YQ1#3" {
		t.Errorf("幂等键 = %q", got)
	}
}
