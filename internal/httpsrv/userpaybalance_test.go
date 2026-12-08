// 余额支付路由的登记约束（2026-12-08）。
//
// ## 为什么这条也要测
//
// 路由表是全站唯一权威登记：漏登 = 请求落到「接口尚未迁移到 Go 实现」，
// 而 `ro` 标错 = 允许 GET 触发扣款。GET 会被浏览器预取、被爬虫抓、
// 被放在 <img> 里触发——一次扣钱就是一个投诉，而且用户完全不知道
// 自己什么时候点的。所以「这条路由存在且必须 POST」值得钉住。
package httpsrv

import "testing"

// TestPayBalanceRouteRegistered 路由必须登记、必须有处理器、必须只接受 POST
func TestPayBalanceRouteRegistered(t *testing.T) {
	r, ok := userHandlers["pay_balance"]
	if !ok {
		t.Fatal("pay_balance 未登记：前端调它只会拿到「接口尚未迁移到 Go 实现」")
	}
	if r.h == nil {
		t.Fatal("pay_balance 没有处理器")
	}
	if r.ro {
		t.Fatal("pay_balance 会当场扣钱，绝不能被标成只读（那会放行 GET，见文件头）")
	}
	if r.pub {
		t.Fatal("pay_balance 必须登录后才能调")
	}
}
