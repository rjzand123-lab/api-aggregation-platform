// 自定义额度包下单入参的解析测试（2026-12-08）。
//
// ## 为什么这条要单独测
//
// 下单请求体有**三种形态**，判据只靠「哪个字段有值」：
//
//	product_id  > 0  → 买商品（金额由商品表决定，用户传的 amount 被忽略）
//	custom_tier > 0  → 自定义额度包（金额或额度由用户填，服务端重算）
//	都没有           → 余额充值（既有契约，不能变）
//
// 判错的后果不对称：
//
//	把充值判成自定义包 → 用户充 10 元余额，到账变成 10 元的额度包
//	把自定义判成充值   → 用户买额度包，到账变成余额
//
// 两种都是「钱没丢、买到的东西完全不对」，而用户无法自己换回来。
// 所以三种形态各自断言一遍，并断言「金额与额度同时给时优先按额度」。
package httpsrv

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// payReqOf 用一段 JSON 造请求并解析
func payReqOf(t *testing.T, body string) (payCreateReq, error) {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/user.php?route=pay_create", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return parsePayCreateBody(r)
}

// TestPayCreateCustomTierBranch 有 custom_tier 时走自定义额度包分支
func TestPayCreateCustomTierBranch(t *testing.T) {
	// 按金额：只给 amount
	req, err := payReqOf(t, `{"custom_tier":4,"amount":1000}`)
	if err != nil {
		t.Fatalf("按金额下单不该报错: %v", err)
	}
	if req.CustomTier != 4 || req.Amount != 1000 || req.CustomTokens != 0 {
		t.Fatalf("解析结果不符: %+v", req)
	}
	if req.ProductID != 0 {
		t.Fatal("自定义单不能带 product_id（否则会走商品分支）")
	}

	// 按额度：只给 tokens
	req, err = payReqOf(t, `{"custom_tier":8,"tokens":50000000}`)
	if err != nil {
		t.Fatalf("按额度下单不该报错: %v", err)
	}
	if req.CustomTier != 8 || req.CustomTokens != 50000000 || req.Amount != 0 {
		t.Fatalf("解析结果不符: %+v", req)
	}

	// 两个都给：额度优先（与 app 层 createPayOrderByReq 的分支顺序一致）
	req, err = payReqOf(t, `{"custom_tier":2,"amount":1000,"tokens":50000000}`)
	if err != nil {
		t.Fatalf("同时给金额与额度不该报错: %v", err)
	}
	if req.CustomTokens != 50000000 {
		t.Fatalf("同时给时应保留额度（额度优先），实际 %+v", req)
	}
}

// TestPayCreateCustomTierRejects 非法档位与「两个都没给」必须拒绝
func TestPayCreateCustomTierRejects(t *testing.T) {
	// 组合掩码 3 不是四档之一：发货侧会折叠成单档、价格却按组合算
	if _, err := payReqOf(t, `{"custom_tier":3,"amount":1000}`); err == nil {
		t.Fatal("组合掩码 3 应被拒绝")
	}
	// 档位 16 不存在
	if _, err := payReqOf(t, `{"custom_tier":16,"amount":1000}`); err == nil {
		t.Fatal("档位 16 应被拒绝")
	}
	// 有档位但金额与额度都没给：算不出要发多少货
	if _, err := payReqOf(t, `{"custom_tier":1}`); err == nil {
		t.Fatal("既没金额也没额度时应拒绝")
	}
}

// TestPayCreateTopupUnchanged 不传 custom_tier 时仍是余额充值（既有契约）
func TestPayCreateTopupUnchanged(t *testing.T) {
	req, err := payReqOf(t, `{"amount":1000}`)
	if err != nil {
		t.Fatalf("余额充值不该报错: %v", err)
	}
	if req.CustomTier != 0 || req.CustomTokens != 0 {
		t.Fatalf("余额充值不该带上自定义字段，实际 %+v", req)
	}
	if req.Amount != 1000 {
		t.Fatalf("金额应为 1000，实际 %d", req.Amount)
	}
	if req.Subject != "余额充值" {
		t.Fatalf("默认标题应为「余额充值」，实际 %q", req.Subject)
	}
}

// TestPayCreateProductIgnoresAmount 商品单忽略用户传的金额
//
// 这是安全边界：金额一旦由客户端决定，攻击者就能把 500 元的商品改成 1 分。
func TestPayCreateProductIgnoresAmount(t *testing.T) {
	req, err := payReqOf(t, `{"product_id":42,"amount":1}`)
	if err != nil {
		t.Fatalf("商品单不该报错: %v", err)
	}
	if req.ProductID != 42 {
		t.Fatalf("商品 id 应为 42，实际 %d", req.ProductID)
	}
	if req.Amount != 0 {
		t.Fatalf("商品单不该保留用户传的金额（可被篡改），实际 %d", req.Amount)
	}
}
