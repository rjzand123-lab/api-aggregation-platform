// 支付方式弹窗的退款说明（2026-12-07）。
//
// 为什么单独一个文件：frontend_assets_test.go 已 468 行，再往里加会继续膨胀；
// 而这条断言守的是**另一件事**——「掏钱那一屏有没有条款提示」，
// 与商品卡渲染、脚本顺序那些回归测试不是同一类问题。
//
// 为什么必须用测试钉住：它坏掉**不报错**。少了这一块，购买照常成功、
// 页面照常渲染，只是从「点购买」到收银台之间再也没有任何退款提示——
// 而确认弹窗按版本只弹一次，老用户第二次买就完全看不到规则。
// 这在争议时是「未尽显著提示义务」（《民法典》第 496 条）。
package httpsrv

import (
	"strings"
	"testing"
)

// TestPayModalShowsRefundNote 支付方式弹窗必须带退款说明，且文案来自唯一来源
func TestPayModalShowsRefundNote(t *testing.T) {
	pm := readAsset(t, "static/js/user-pay-method.js")
	note := readAsset(t, "static/js/user-pay-refund-note.js")
	rules := readAsset(t, "static/js/user-refund-rules.js")

	// 弹窗 HTML 必须真的插入说明块。写死成 window.PayRefundNote.html() 而不是
	// 内联文案：条款正文只允许有一个来源（user-refund-rules.js）。
	if !strings.Contains(pm, "PayRefundNote") {
		t.Fatal("支付方式弹窗未插入 PayRefundNote —— 掏钱那一屏没有任何退款提示")
	}
	// 说明块必须取自 RefundRules.shortHTML()，不能在别处另写一份文案
	if !strings.Contains(note, "shortHTML") {
		t.Fatal("PayRefundNote 未使用 RefundRules.shortHTML()（条款正文必须唯一来源）")
	}
	// 三档结论是「显著提示」的实质内容，缺一条等于没提示
	for _, want := range []string{"完全没用过", "用过一部分", "用完或过期", "不会自动打款"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("退款极简摘要缺少必要表述 %q", want)
		}
	}
	// shortHTML 必须真的导出，否则 PayRefundNote 静默返回空串（不报错）
	if !strings.Contains(rules, "shortHTML") || !strings.Contains(rules, "return { VERSION, NOTICE_ID") {
		t.Fatal("RefundRules 未导出 shortHTML —— 支付弹窗会静默少一条提示")
	}
}

// TestRefundNoteScriptOrder 两个页面都必须按「规则 → 确认 → 说明 → 支付方式」加载
//
// 顺序错的表现是静默的：PayRefundNote 在拼 HTML 时读不到 window.RefundRules
// 就返回空串，弹窗照常出现、只是少了一整块提示。
func TestRefundNoteScriptOrder(t *testing.T) {
	// 注意：shop.html 里 user-pay-method.js 排得比规则脚本**早**
	// （它只在 choose() 时才读 window.PayRefundNote，加载顺序不影响），
	// 所以这里只钉「说明模块必须晚于它依赖的两个」这一条真正的硬约束。
	// 两者坏掉都不报错，只表现成「弹窗里少一整块提示」。
	for _, page := range []string{"user/shop.html", "user/orders.html"} {
		html := readAsset(t, page)
		assertOrder(t, html, page,
			"user-refund-rules.js",
			"user-shop-notice.js",
			"user-pay-refund-note.js",
		)
	}
	// 订单页此前完全没有退款规则脚本：续付也是买额度包，同样要提示
	orders := readAsset(t, "user/orders.html")
	if !strings.Contains(orders, "user-pay-refund-note.js") {
		t.Fatal("orders.html 未加载 PayRefundNote —— 续付时没有任何退款提示")
	}
}

// TestPayModalRefundNoteCSS 说明块样式必须存在（缺了就是一行没底色的裸文字）
func TestPayModalRefundNoteCSS(t *testing.T) {
	css := readAsset(t, "static/css/user-pay-method.css")
	for _, want := range []string{".pm-refund", ".pm-refund .rn-short", ".pm-refund-more"} {
		if !strings.Contains(css, want) {
			t.Fatalf("支付方式样式缺少 %q", want)
		}
	}
}
