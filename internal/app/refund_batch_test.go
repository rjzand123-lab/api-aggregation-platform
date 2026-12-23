// 历史批次回填的解析逻辑测试（2026-12-07）。
//
// 回填靠 remark 里那句「订单 YQ... 购买商品#12「中级包」」找回商品 id，
// 再按「同用户 + 同商品 + 批次创建前最近一笔已支付订单」关联。
// 解析错误的后果是**关联到错的订单**（拿别人的单去折算这笔钱），
// 所以这里把「宁可不认」的那些边界逐条钉住。
package app

import "testing"

// TestProductIDFromGrantRemark 正常形状与边界
func TestProductIDFromGrantRemark(t *testing.T) {
	cases := []struct {
		remark string
		want   int
	}{
		{"订单 YQ20261207120000ABCD 购买商品#12「中级包」", 12},
		{"订单 YQ1 购买商品#7", 7},
		{"购买商品#3", 3},
		// 订单号里的数字不能被当成商品 id
		{"订单 YQ20261207120000 购买商品#664「高级包」 已退款", 664},
		// 「购买商品#」后面没有数字：不认
		{"订单 YQ1 购买商品#", 0},
		{"订单 YQ1 购买商品#abc", 0},
		// 没有这个标记（手工发放 / 每日赠送）：不认
		{"管理员手工发放", 0},
		{"", 0},
		// 超过 9 位一定是脏数据：不认（宁可留空让人指定）
		{"购买商品#1234567890", 0},
		{"购买商品#999999999", 999999999},
	}
	for _, c := range cases {
		if got := ProductIDFromGrantRemark(c.remark); got != c.want {
			t.Errorf("ProductIDFromGrantRemark(%q) = %d，期望 %d", c.remark, got, c.want)
		}
	}
}

// TestRefundIdemKeyGeneration 同一订单的不同代申请键必须不同（否则被拒后无法再申请）
func TestRefundIdemKeyGeneration(t *testing.T) {
	a := refundIdemKey("YQ9", 0)
	b := refundIdemKey("YQ9", 1)
	if a == b {
		t.Fatalf("不同代的幂等键相同：%q", a)
	}
	// 同代必须相同：并发两次申请要撞同一个键，才能被唯一索引裁决
	if refundIdemKey("YQ9", 1) != b {
		t.Fatal("同代幂等键不稳定，并发保护失效")
	}
}
