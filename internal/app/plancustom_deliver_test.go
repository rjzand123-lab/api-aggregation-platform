// 自定义额度包的发货回归测试（2026-12-08，需本机 MySQL，连不上则跳过）。
//
// ## 为什么必须有这一条
//
// 自定义额度包**没有商品行**（用户自己填金额，商品表里没有这一条），
// 它的货全部由订单快照描述。发货侧原来的判据是
//
//	order.HasSnapshot && order.ProductID != ""
//
// 自定义单的 product_id 是 NULL，于是会被判成「没挂商品 = 充值」——
// 用户付了额度包的钱，到账却变成余额。这个错误**不会报错**：余额加了，
// 订单标成「已发货」，一切看起来都正常，只有用户知道自己买错了东西，
// 而他没有任何办法自己换回来。
//
// 所以这里直接造一笔「有快照、没有 product_id」的订单，走真实的入账路径，
// 断言发的是额度包而不是余额。
package app

import (
	"fmt"
	"testing"
	"time"
)

// newSnapshotOrder 造一笔「只靠快照描述」的订单（模拟自定义额度包）
//
// 走真实 INSERT 而不是手工拼结构体：PayOrderByNo 的读回逻辑（快照列是否
// 被正确读成 HasSnapshot）本身就是被测对象之一——漏读时下单能成功，
// 回调也能成功，只是永远发不出货。
func newSnapshotOrder(t *testing.T, a *App, userID int, amountFen, tierMask int, tokens int64) *PayOrder {
	t.Helper()
	no := fmt.Sprintf("YQCUST%d", time.Now().UnixNano())
	_, _, err := a.DB.Exec(
		`INSERT INTO pay_orders
		  (out_trade_no, user_id, amount, subject, product_id, status,
		   product_kind, snap_tier_mask, snap_token_limit, snap_expire_days)
		 VALUES (?,?,?,?,NULL,?,?,?,?,0)`,
		no, userID, amountFen, "自定义额度包·测试", PayStatusCreated,
		ProductKindQuota, tierMask, tokens)
	if err != nil {
		t.Fatalf("插入自定义订单失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM pay_orders WHERE out_trade_no = ?", no) })
	order, err := a.PayOrderByNo(no)
	if err != nil || order == nil {
		t.Fatalf("读回自定义订单失败: %v", err)
	}
	return order
}

// TestDeliverCustomQuotaWithoutProduct 无商品行的快照单必须发额度包，不能充余额
func TestDeliverCustomQuotaWithoutProduct(t *testing.T) {
	a := newDeliverTestApp(t)
	uid := newDeliverTestUser(t, a, 0)
	const tokens = int64(110595001)
	order := newSnapshotOrder(t, a, uid, 1000, 1, tokens)

	if !order.HasSnapshot {
		t.Fatal("读回订单时快照没被识别（HasSnapshot=false），发货会退化成充值")
	}
	if err := a.settlePaidOrder(order, "PLATCUST1"); err != nil {
		t.Fatalf("入账不应报错: %v", err)
	}
	// ① 必须发了一份额度包，额度与快照一致
	rows := userGrantRows(t, a, uid)
	if len(rows) != 1 {
		t.Fatalf("应发 1 份额度包，实际 %d 份", len(rows))
	}
	if got := int64Of(rows[0], "token_limit"); got != tokens {
		t.Fatalf("额度应为 %d，实际 %d", tokens, got)
	}
	if mask := intOf(rows[0], "tier_mask"); mask != 1 {
		t.Fatalf("档位应为 1（初级），实际 %d", mask)
	}
	// ② 余额一分不能加：加了就是「买额度包变成充值」
	if bal := userBalanceOf(t, a, uid); bal != 0 {
		t.Fatalf("自定义额度包不该充余额，实际余额 %v 元", bal)
	}
	// ③ 订单必须标成已发货，否则会被审计任务当成「钱收了货没发」
	if st := deliverStateOf(t, a, order.OutTradeNo); st != DeliverStateDone {
		t.Fatalf("发货状态应为 %s，实际 %q", DeliverStateDone, st)
	}
}

// TestDeliverCustomQuotaRepeatSafe 重复回调不得发两份
//
// 自定义单没有库存这一层「天然的幂等闸」，重复发货的代价是白送一整份额度。
// 幂等靠的是入账那条 status='CREATED' 的条件 UPDATE（见 settlePaidOrder）。
func TestDeliverCustomQuotaRepeatSafe(t *testing.T) {
	a := newDeliverTestApp(t)
	uid := newDeliverTestUser(t, a, 0)
	order := newSnapshotOrder(t, a, uid, 1000, 2, 50000000)

	if err := a.settlePaidOrder(order, "PLATCUST2"); err != nil {
		t.Fatalf("首次入账失败: %v", err)
	}
	// 第二次回调：订单已是 PAID，条件 UPDATE 影响 0 行
	if err := a.settlePaidOrder(order, "PLATCUST2"); err != nil {
		t.Fatalf("重复回调不该报错: %v", err)
	}
	if rows := userGrantRows(t, a, uid); len(rows) != 1 {
		t.Fatalf("重复回调只能有 1 份额度包，实际 %d 份", len(rows))
	}
}

// TestCustomGrantRemarkNoProductID 备注不能出现「购买商品#0」
//
// 退款对账靠「购买商品#<id>」回查商品（见 refund_backfill.go）。自定义包
// 没有商品，写成 #0 会让回填逻辑把它当成认不出商品的脏数据，退款时只能人工。
func TestCustomGrantRemarkNoProductID(t *testing.T) {
	a := newDeliverTestApp(t)
	uid := newDeliverTestUser(t, a, 0)
	order := newSnapshotOrder(t, a, uid, 2000, 4, 76034063)
	if err := a.settlePaidOrder(order, "PLATCUST3"); err != nil {
		t.Fatalf("入账失败: %v", err)
	}
	rows := userGrantRows(t, a, uid)
	if len(rows) != 1 {
		t.Fatalf("应发 1 份额度包，实际 %d 份", len(rows))
	}
	remark := strOf(rows[0], "remark")
	if len(remark) > 0 && containsSub(remark, "购买商品#0") {
		t.Fatalf("自定义包备注不该出现「购买商品#0」，实际 %q", remark)
	}
	if !containsSub(remark, "自定义额度包") {
		t.Fatalf("自定义包备注应写明是自定义额度包，实际 %q", remark)
	}
}

// containsSub 子串判断（避免为一条断言引入 strings 包别名冲突）
func containsSub(s, sub string) bool {
	if len(sub) == 0 || len(s) < len(sub) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
