package app

import (
	"errors"
	"strings"
	"testing"

	"aiapigo/internal/app/usergrant"
)

// TestUncoveredUnitsKeepsRatio 换算必须**保住比例**（审查 #4 的核心）
//
// ratio = leftover/total 是「未覆盖部分占多少金额」的唯一依据。这次的修法是把
// 分子分母一起搬到金额加权量纲，因此换算后 money/billed 的比例必须与换算前
// 完全一致（误差只允许来自整数取整）。
//
// 若有人只把分母换成金额加权、分子仍是计费 token 个数，这条测试会立刻挂
// （比值会偏约 3.37 倍），而那正是审查 #4 指出的 bug 形态。
func TestUncoveredUnitsKeepsRatio(t *testing.T) {
	billedTotal := int64(100_000_000)
	moneyTotal := int64(46_030_151) // 金额加权量纲，真实画像下约 3.37 倍于旧口径
	for _, leftover := range []int64{500_000, 13_640_000, 1} {
		got := uncoveredUnits(leftover, billedTotal, moneyTotal)
		wantRatio := float64(leftover) / float64(billedTotal)
		gotRatio := float64(got) / float64(moneyTotal)
		if diff := wantRatio - gotRatio; diff > 1e-6 || diff < -1e-6 {
			t.Fatalf("比例必须保持：leftover=%d want=%.8f got=%.8f（got=%d）",
				leftover, wantRatio, gotRatio, got)
		}
	}
}

// TestUncoveredUnitsGuards 边界：任何一侧为 0 都返回 0，且不得超过总量
func TestUncoveredUnitsGuards(t *testing.T) {
	cases := []struct{ leftover, billed, money, want int64 }{
		{0, 100, 100, 0},
		{10, 0, 100, 0},
		{10, 100, 0, 0},
		{-5, 100, 100, 0},
		// 脏数据：未覆盖量大于合计（不该发生）→ 夹到总量，绝不放大金额
		{500, 100, 100, 100},
	}
	for _, c := range cases {
		if got := uncoveredUnits(c.leftover, c.billed, c.money); got != c.want {
			t.Errorf("uncoveredUnits(%d,%d,%d)=%d want %d",
				c.leftover, c.billed, c.money, got, c.want)
		}
	}
}

// TestConsumeRetryableOnlyForSafeFailures 只重试「上一次一定没生效」的错误
//
// 重试写库有二次扣减的风险，所以白名单必须窄：锁竞争与连接断开都是
// MySQL 已经回滚的状态；语法错/唯一键冲突重试只会重复失败。
func TestConsumeRetryableOnlyForSafeFailures(t *testing.T) {
	yes := []string{
		"mydb: error 1213: Deadlock found when trying to get lock",
		"mydb: error 1205: Lock wait timeout exceeded",
		"mydb: error 2013: Lost connection to MySQL server during query",
		"read tcp 127.0.0.1: i/o timeout",
		"write tcp: broken pipe",
	}
	for _, s := range yes {
		if !consumeRetryable(errors.New(s)) {
			t.Errorf("应可重试：%s", s)
		}
	}
	no := []string{
		"mydb: error 1062: Duplicate entry",
		"mydb: error 1054: Unknown column",
		"mydb: error 1146: Table doesn't exist",
	}
	for _, s := range no {
		if consumeRetryable(errors.New(s)) {
			t.Errorf("不应重试：%s", s)
		}
	}
	if consumeRetryable(nil) {
		t.Error("nil 错误不应判为可重试")
	}
}

// TestInsufficientBalanceErrorReadable 余额不足的错误必须能读出差额
//
// 这条错误会出现在日志与管理端操作反馈里，「扣成 0 了」和「应收 5 元实扣 1 元」
// 对排查是两件完全不同的事，所以文案里三项数字都必须有。
func TestInsufficientBalanceErrorReadable(t *testing.T) {
	err := &insufficientBalanceError{Want: 5, Got: 1, Floor: 0}
	msg := err.Error()
	for _, want := range []string{"余额不足", "5", "1", "4"} {
		if !strings.Contains(msg, want) {
			t.Errorf("错误文案缺少 %q：%s", want, msg)
		}
	}
}

// TestPlanTokensAnchorMatchesLegacySweep 锚模型倍率 1/1/1 时逐 token 与旧口径相同
//
// ## 为什么是 sweep 而不是一个用例
//
// 原来的 planbilled_test.go 只测了 a==nil / model=="" 这条**短路**分支，
// 真正走 CrossModelMultiplier 的路径一次都没被执行过（那条路径上逐项
// round、缓存整除都是新的），等于没测。这里覆盖正常域（三项非负、命中不超
// 输入）的整片组合，把「合并实现不得改口径」钉死。
//
// 脏数据（负 Completion、Cached > Prompt）上的**有意差异**见下一个测试。
func TestPlanTokensAnchorMatchesLegacySweep(t *testing.T) {
	anchor := usergrant.PartMultiplier{Hit: 1, Miss: 1, Out: 1}
	prompts := []int{0, 1, 9, 10, 11, 99, 100, 1500, 28500, 30000, 930000, 1 << 20}
	for _, prompt := range prompts {
		// 含 >100% 的「命中超过输入」（Anthropic 形状的源就是这种形态），
		// 旧口径在那里只把未命中钳 0，合并实现必须一致。
		for _, hitPct := range []int{0, 1, 50, 90, 93, 99, 100, 150, 500} {
			cached := prompt * hitPct / 100
			for _, completion := range []int{0, 1, 9, 10, 150, 10000} {
				u := Usage{Prompt: prompt, Completion: completion, Cached: cached}
				want := legacyTokenPlanTokens(u)
				if got := PlanTokens(u, anchor); got != want {
					t.Fatalf("锚模型口径变了：u=%+v old=%d new=%d", u, want, got)
				}
				// 两个便捷入口必须与唯一实现一致（防止有人再写第三份）
				if got := TokenPlanTokens(u); got != want {
					t.Fatalf("TokenPlanTokens 与 PlanTokens 不一致：u=%+v old=%d got=%d", u, want, got)
				}
				// 真实链路：锚模型走 CrossModelMultiplier 的特判（不查库）
				if got := planBilledTokens(u, &App{}, 0, "deepseek-flash"); got != want {
					t.Fatalf("planBilledTokens 锚模型不一致：u=%+v old=%d got=%d", u, want, got)
				}
			}
		}
	}
}

// TestPlanTokensDirtyInputChargesInsteadOfGivingAway 脏数据不得变成整笔免单
//
// ## 与旧口径的有意差异（2026-12-07 收敛时确认）
//
//	输入 Prompt=100 / Completion=-200
//	  旧 TokenPlanTokens  100 - 200 + 0 = -100 → 钳成 0（这通调用白送）
//	  现在                completion 按 0，收未命中的 100
//
// 方向是 fail-closed：负 token 只可能是脏数据（回滚/校正/上游改字段），
// 而旧行为把整笔计费抹成 0，等于给脏数据开了一道免单后门。钱的路径
// （BillingCost）本来就是逐项钳负的，现在两边同口径。
func TestPlanTokensDirtyInputChargesInsteadOfGivingAway(t *testing.T) {
	u := Usage{Prompt: 100, Completion: -200, Cached: 0}
	if got := PlanTokens(u, usergrant.PartMultiplier{Hit: 1, Miss: 1, Out: 1}); got != 100 {
		t.Fatalf("负输出不得冲掉未命中部分的计费：got=%d want=100", got)
	}
	if old := legacyTokenPlanTokens(u); old != 0 {
		t.Fatalf("旧口径的参照值应为 0（记录差异用），实际 %d", old)
	}
	// Cached > Prompt：命中量**不**钳到 prompt（旧口径如此，且有测试钉住；
	// Anthropic 形状的源本来就把 cache 单独计），只有未命中钳到 0。
	u = Usage{Prompt: 10, Completion: 0, Cached: 100}
	if got := SplitUsage(u); got.Hit != 100 || got.Miss != 0 {
		t.Fatalf("Cached > Prompt 应保留命中量、未命中归零，实际 %+v", got)
	}
	// 缓存不打折（2026-12-07）：Cached=100 全量计入，未命中钳 0 → 记 100。
	if got := TokenPlanTokens(u); got != 100 {
		t.Fatalf("缓存应全量计入（Cached=100、未命中钳 0），实际 %d", got)
	}
}

// TestSplitUsageClampsPrompt 负输入量按 0，且三项都非负
func TestSplitUsageClampsPrompt(t *testing.T) {
	cases := []struct {
		name string
		in   Usage
		want usergrant.PartUsage
	}{
		{"全负", Usage{Prompt: -100, Completion: -100, Cached: -100}, usergrant.PartUsage{}},
		{"负输入但输出为正", Usage{Prompt: -5, Completion: 7, Cached: 0}, usergrant.PartUsage{Out: 7}},
		{"负缓存", Usage{Prompt: 100, Completion: 0, Cached: -9}, usergrant.PartUsage{Miss: 100}},
		// 命中超输入：命中量保留（旧口径 + 有测试钉住），只把未命中钳 0
		{"命中超输入", Usage{Prompt: 100, Completion: 0, Cached: 250}, usergrant.PartUsage{Hit: 250}},
		{"正常", Usage{Prompt: 100, Completion: 10, Cached: 90}, usergrant.PartUsage{Hit: 90, Miss: 10, Out: 10}},
	}
	for _, c := range cases {
		if got := SplitUsage(c.in); got != c.want {
			t.Errorf("%s: SplitUsage(%+v)=%+v want %+v", c.name, c.in, got, c.want)
		}
	}
}
