// 余额购买额度包的测试（需本机 MySQL，连不上则跳过）。
//
// ## 为什么这些用例值得写
//
// 这条链路会**当场扣真钱**，且扣完不可撤销。三条不变式里任何一条破了，
// 用户都会实实在在地损失余额：
//
//	① 只扣充值余额，赠送额一分不动（赠送额是平台白送的，不能买包）
//	② 不够就不买，且不扣钱、不占库存（不能出现「扣了钱没买到」）
//	③ 同一个幂等键只扣一次（双击 / 重试 / 浏览器重发都不能重复扣钱）
//
// 前两条是需求方逐条拍板的口径（A/A/A），第三条是资金安全底线。
package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// newBalancePayTestApp 在通用发货夹具之上，再保证「余额支付两列 + 唯一索引」存在
//
// 用生产的迁移项而不是手写 DDL：手写一份就等于第二份定义，迟早与
// migrate_balancepay.go 漂移，那时测试是绿的、生产却因列不同而失败。
func newBalancePayTestApp(t *testing.T) *App {
	t.Helper()
	a := newDeliverTestApp(t)
	for _, c := range schemaMigrationsBalancePay {
		if a.columnExists(c.Table, c.Column) {
			continue
		}
		if !a.addColumn(c) {
			t.Skipf("测试库缺列 %s.%s 且加不上，跳过", c.Table, c.Column)
		}
	}
	// 唯一索引是幂等的「重复提交」唯一保证，缺了它本文件的核心用例会假绿。
	// 已存在时 CREATE INDEX 报 1061，忽略即可。
	for _, idx := range schemaIndexesBalancePay {
		a.DB.Exec(idx.SQL)
	}
	// 刚补的列必须让探测缓存失效（它有 60 秒缓存，且是包级变量）
	a.resetPayOrderColsCache()
	return a
}

// setUserMoney 直接摆好用户的两个口袋（总余额 / 其中赠送）
//
// 直接写库而不是调余额内核：内核会写流水与批次，而这里要的是一个
// **确定的起点**——用例的每一条断言都建立在「充值余额正好是多少」上。
func setUserMoney(t *testing.T, a *App, userID int, balance, granted float64) {
	t.Helper()
	if _, _, err := a.DB.Exec(
		"UPDATE users SET balance = ?, granted_balance = ? WHERE id = ?",
		balance, granted, userID); err != nil {
		t.Fatalf("设置用户余额失败: %v", err)
	}
}

// moneyOf 读用户的两个口袋
func pocketsOf(t *testing.T, a *App, userID int) (balance, granted float64) {
	t.Helper()
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		t.Fatalf("读用户余额失败: %v", err)
	}
	return floatOf(row, "balance"), floatOf(row, "granted_balance")
}

// newBalancePayTestProduct 插一个按余额可买的商品（额度包 / 月卡 / 充值）
func newBalancePayTestProduct(t *testing.T, a *App, kind string, priceFen int) int {
	t.Helper()
	name := fmt.Sprintf("__test_balpay_%s_%d", kind, time.Now().UnixNano())
	_, lastID, err := a.DB.Exec(
		`INSERT INTO products (name, kind, price_fen, tier_mask, token_limit, expire_days, stock, enabled)
		 VALUES (?,?,?,?,?,?,10,1)`,
		name, kind, priceFen, 1, int64(1000000), 30)
	if err != nil {
		t.Fatalf("插入测试商品失败: %v", err)
	}
	id := int(lastID)
	t.Cleanup(func() { a.DB.Exec("DELETE FROM products WHERE id = ?", id) })
	return id
}

// newBalancePayTestUser 建测试用户，并登记订单清理
func newBalancePayTestUser(t *testing.T, a *App) int {
	t.Helper()
	id := newDeliverTestUser(t, a, LevelPaid)
	t.Cleanup(func() { a.DB.Exec("DELETE FROM pay_orders WHERE user_id = ?", id) })
	return id
}

// TestBalanceBuyDeductsTopupOnly 只扣充值余额，赠送额一分不动
//
// 需求原话「记住是充值余额」：赠送额是平台白送的，用它买包等于把赠品变现。
func TestBalanceBuyDeductsTopupOnly(t *testing.T) {
	a := newBalancePayTestApp(t)
	uid := newBalancePayTestUser(t, a)
	// 总 100 里含 20 赠送 → 充值余额 80；商品 30 元
	setUserMoney(t, a, uid, 100, 20)
	pid := newBalancePayTestProduct(t, a, ProductKindQuota, 3000)

	res, err := a.BuyProductWithBalance(uid, pid, "testidem0001")
	if err != nil {
		t.Fatalf("余额购买失败: %v", err)
	}
	bal, granted := pocketsOf(t, a, uid)
	if roundTo(bal, 6) != 70 {
		t.Fatalf("总余额应为 70（100-30），实际 %v", bal)
	}
	if roundTo(granted, 6) != 20 {
		t.Fatalf("赠送余额必须一分不动（应 20），实际 %v", granted)
	}
	if res.AmountFen != 3000 {
		t.Fatalf("扣款金额应为 3000 分，实际 %d", res.AmountFen)
	}
	// 订单必须当场是已支付，且标明支付方式，否则退款时不知道该退回哪里
	order := res.Order
	if order.Status != PayStatusPaid {
		t.Fatalf("订单状态应为 PAID，实际 %q", order.Status)
	}
	if order.PayMethod != PayMethodBalance {
		t.Fatalf("订单支付方式应为 balance，实际 %q", order.PayMethod)
	}
	// 货必须已发出：额度包批次真的落库了
	if rows := userGrantRows(t, a, uid); len(rows) != 1 {
		t.Fatalf("应发 1 份额度包，实际 %d 份", len(rows))
	}
	if st := deliverStateOf(t, a, order.OutTradeNo); st != DeliverStateDone {
		t.Fatalf("发货状态应为 DELIVERED，实际 %q", st)
	}
}

// TestBalanceBuyIdempotent 同一个幂等键只扣一次钱、只扣一份库存
//
// 双击 / 网络重试 / 浏览器重发都会带同一个键，任何一次重复扣款都是资损；
// 而重复扣款用户没法自己撤销，只能来投诉。
func TestBalanceBuyIdempotent(t *testing.T) {
	a := newBalancePayTestApp(t)
	uid := newBalancePayTestUser(t, a)
	setUserMoney(t, a, uid, 100, 0)
	pid := newBalancePayTestProduct(t, a, ProductKindQuota, 3000)

	first, err := a.BuyProductWithBalance(uid, pid, "testidem0002")
	if err != nil {
		t.Fatalf("首次购买失败: %v", err)
	}
	second, err := a.BuyProductWithBalance(uid, pid, "testidem0002")
	if err != nil {
		t.Fatalf("重复提交不该报错（幂等命中）: %v", err)
	}
	if !second.Duplicated {
		t.Fatal("重复提交应标记为幂等命中")
	}
	if second.Order.OutTradeNo != first.Order.OutTradeNo {
		t.Fatalf("幂等命中应返回同一张订单，实际 %s vs %s",
			second.Order.OutTradeNo, first.Order.OutTradeNo)
	}
	bal, _ := pocketsOf(t, a, uid)
	if roundTo(bal, 6) != 70 {
		t.Fatalf("重复提交不得二次扣款（余额应仍为 70），实际 %v", bal)
	}
	// 库存也只能扣一份：多占的那份会让别的用户买不到
	if stock, _ := productRow(t, a, pid); stock != 9 {
		t.Fatalf("库存应只扣 1 份（剩 9），实际 %d", stock)
	}
}

// TestBalanceBuyRefusesGrantedOnly 只有赠送额时买不了，且一分钱不扣
//
// 这是「记住是充值余额」最容易被写错的地方：若判据用 balance，
// 这里就会通过——用户拿平台白送的钱换走了真金白银的额度包。
func TestBalanceBuyRefusesGrantedOnly(t *testing.T) {
	a := newBalancePayTestApp(t)
	uid := newBalancePayTestUser(t, a)
	setUserMoney(t, a, uid, 30, 30) // 充值余额 0，赠送 30
	pid := newBalancePayTestProduct(t, a, ProductKindQuota, 3000)

	_, err := a.BuyProductWithBalance(uid, pid, "testidem0003")
	if err == nil {
		t.Fatal("只有赠送额时不得购买成功")
	}
	if !strings.Contains(err.Error(), "充值余额不足") {
		t.Fatalf("错误文案应说明充值余额不足，实际 %q", err.Error())
	}
	// 差额必须说清楚：够不够、差多少是用户决定「去充多少」的唯一依据
	if !strings.Contains(err.Error(), "30.00") {
		t.Fatalf("错误文案应带上还差多少钱，实际 %q", err.Error())
	}
	if bal, granted := pocketsOf(t, a, uid); roundTo(bal, 6) != 30 || roundTo(granted, 6) != 30 {
		t.Fatalf("拒绝时不得动余额（应 30/30），实际 %v/%v", bal, granted)
	}
	// 库存也不能被白占：失败路径必须把货还回货架
	if stock, _ := productRow(t, a, pid); stock != 10 {
		t.Fatalf("拒绝时不得占库存（应剩 10），实际 %d", stock)
	}
}

// TestBalanceBuyRejectsTopupProduct 余额充值不能用余额买
//
// 用余额买余额是「左口袋进右口袋」，还会让退款不知道该退回哪里。
func TestBalanceBuyRejectsTopupProduct(t *testing.T) {
	a := newBalancePayTestApp(t)
	uid := newBalancePayTestUser(t, a)
	setUserMoney(t, a, uid, 100, 0)
	pid := newBalanceBuyTestTopup(t, a)
	if _, err := a.BuyProductWithBalance(uid, pid, "testidem0004"); err == nil {
		t.Fatal("余额充值商品不得用余额购买")
	}
	if bal, _ := pocketsOf(t, a, uid); roundTo(bal, 6) != 100 {
		t.Fatalf("拒绝时不得扣款（应仍为 100），实际 %v", bal)
	}
}

// newBalanceBuyTestTopup 插一个 kind=topup 的商品
func newBalanceBuyTestTopup(t *testing.T, a *App) int {
	t.Helper()
	name := fmt.Sprintf("__test_balpay_topup_%d", time.Now().UnixNano())
	_, lastID, err := a.DB.Exec(
		`INSERT INTO products (name, kind, price_fen, stock, enabled) VALUES (?,?,?,10,1)`,
		name, ProductKindTopup, 1000)
	if err != nil {
		t.Fatalf("插入充值商品失败: %v", err)
	}
	id := int(lastID)
	t.Cleanup(func() { a.DB.Exec("DELETE FROM products WHERE id = ?", id) })
	return id
}

// TestBalanceIdemValid 幂等键的形状校验
//
// 只接受字母数字与 - _：它既是唯一索引的一部分，也要进 SQL 参数。
func TestBalanceIdemValid(t *testing.T) {
	cases := []struct {
		in string
		ok bool
	}{
		{"testidem0001", true},
		{"b-0123456789_abc", true},
		{"short", false},
		{"", false},
		{"has space 1", false},
		{"has;semicolon", false},
		{strings.Repeat("a", 65), false},
	}
	for _, c := range cases {
		if got := balanceIdemValid(c.in); got != c.ok {
			t.Fatalf("balanceIdemValid(%q) = %v，应为 %v", c.in, got, c.ok)
		}
	}
}
