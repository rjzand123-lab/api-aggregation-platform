// 管理端订单清理路由适配器（五参数 → 二参数）。
//
// 与 adminpayorders_handler.go 同一做法：路由表要求
// (s, w, r, route, sess) 五参数，而清理只用得到 r（参数全在 query）。
package httpsrv

import "net/http"

// adminPayOrdersPurgeHandler pay_orders_purge 路由适配器
func adminPayOrdersPurgeHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminPayOrdersPurge(w, r)
}
