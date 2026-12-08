// 余额支付订单的退款：钱必须退回余额（2026-12-08）。
//
// ## 这条用例锁的是什么
//
// 退款审核原本只做三件事：退款单通过、订单 PAID → REFUNDED、作废额度批次。
// 那套逻辑默认「钱走支付平台收的，实际打款在线下完成」。余额支付不同：
// 钱是我们自己当场从余额扣的，没有平台单可退。
//
// 曾写成「有批次就作废批次，没批次才退余额」的 else-if 链——于是余额买的
// 额度包退款后**包没了、钱也没了**，比不退款更糟。这条用例就钉这个洞。
package app

import "testing"

// TestBalanceBuyRefundReturnsToBalance 余额买的包退款后，钱回到余额
func TestBalanceBuyRefundReturnsToBalance(t *testing.T) {
	a := newBalancePayTestApp(t)
	// 退款单建表（与服务端同一份 DDL，幂等）
	for _, sql := range schemaMigrationRefundTables {
		if _, _, err := a.DB.Exec(sql); err != nil {
			t.Skipf("建 pay_refunds 失败，跳过：%v", err)
		}
	}
	if !a.refundBatchHasOrderNo() {
		t.Skip("测试库缺 order_no 列，无法关联批次，跳过")
	}

	uid := newBalancePayTestUser(t, a)
	setUserMoney(t, a, uid, 100, 0)
	pid := newBalancePayTestProduct(t, a, ProductKindQuota, 3000)
	t.Cleanup(func() { a.DB.Exec("DELETE FROM pay_refunds WHERE user_id = ?", uid) })

	buy, err := a.BuyProductWithBalance(uid, pid, "testidem0005")
	if err != nil {
		t.Fatalf("余额购买失败: %v", err)
	}
	if bal, _ := pocketsOf(t, a, uid); roundTo(bal, 6) != 70 {
		t.Fatalf("买完应剩 70 元，实际 %v", bal)
	}

	// 全额申请（额度一分没动，可退 = 实付）
	refund, created, err := a.PayRefundApply(uid, buy.Order.OutTradeNo, "测试退款", 0)
	if err != nil || !created {
		t.Fatalf("申请退款失败: created=%v err=%v", created, err)
	}
	if refund.RefundableFen != 3000 {
		t.Fatalf("未使用时应可退全额 3000 分，实际 %d", refund.RefundableFen)
	}

	if _, err := a.PayRefundReview(refund.ID, true, 0, "tester", "用例通过"); err != nil {
		t.Fatalf("审核通过失败: %v", err)
	}

	// 钱必须回到余额（不是「线下打款」——余额支付没有线下这一说）
	if bal, granted := pocketsOf(t, a, uid); roundTo(bal, 6) != 100 || roundTo(granted, 6) != 0 {
		t.Fatalf("退款后余额应回到 100/赠送 0，实际 %v/%v", bal, granted)
	}
	// 货必须收回：批次作废（已用顶到上限 + 停用），而不是删掉——
	// 删掉会把「这一批发过、退过多少钱」的证据一起抹掉。
	row, err := a.DB.QueryRow(
		"SELECT token_limit, token_used, enabled FROM user_extra_grant_batches WHERE user_id = ?", uid)
	if err != nil || row == nil {
		t.Fatalf("读回额度批次失败: %v", err)
	}
	if lim, used := int64Of(row, "token_limit"), int64Of(row, "token_used"); used != lim || lim <= 0 {
		t.Fatalf("批次额度应被作废（已用=上限 %d），实际已用 %d", lim, used)
	}
	if intOf(row, "enabled") != 0 {
		t.Fatal("作废后批次必须停用（enabled=0），否则它仍会被扣减")
	}
	// 订单状态必须是已退款，否则统计与前端都会说谎
	order, err := a.PayOrderByNo(buy.Order.OutTradeNo)
	if err != nil || order == nil {
		t.Fatalf("读回订单失败: %v", err)
	}
	if order.Status != PayStatusRefunded {
		t.Fatalf("订单状态应为 REFUNDED，实际 %q", order.Status)
	}
}
