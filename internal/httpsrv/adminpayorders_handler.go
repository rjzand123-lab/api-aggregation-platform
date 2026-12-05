// 管理端订单路由适配器。
//
// 路由表要求 (s, w, r, route, sess) 五参数，而订单列表只用得到 r ——
// 筛选条件全在 URL query 里。适配器在这里收窄签名，与 adminlogs.go 同一做法。
package httpsrv

import "net/http"

// adminPayOrdersHandler pay_orders 路由适配器
func adminPayOrdersHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminPayOrdersList(w, r)
}
