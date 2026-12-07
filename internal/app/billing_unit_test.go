package app

import (
	"errors"
	"strings"
	"testing"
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
