// 用户端商品接口：products_public（可购买的商品列表）。
//
// 为什么单独一个文件而不是并进 userpay.go：那个文件是「下单与查单」，
// 要跟外部支付平台交互；本文件只读一张本地表，没有外部依赖，
// 失败面完全不同（前者怕平台抖动，后者怕读库失败）。
//
// 为什么不返回后台备注（remark）：那是管理员写给自己的（比如「渠道A采购价」），
// 属于经营信息，不该出现在用户页面。
package httpsrv

import "net/http"

// userProductsHandler 路由适配器（签名收窄到本域需要的参数）
func userProductsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.userProductsPublic(w, r)
}

// userProductsPublic 可购买的商品列表
//
// **库存为 0 的商品也会返回**，这是本接口唯一容易写错的地方：
// 过滤掉它们，用户看到的就是「商品消失了」而不是「卖完了」，
// 而这两种反馈对购买决策的影响完全不同——前者像是页面出错，
// 后者是明确的「下次早点来」。前端据 stock 决定显示「已售罄」并置灰按钮。
//
// 下架（enabled=0）的商品不返回：下架就是「不让卖了」，
// 与「卖完了」是两件事，前者不该让用户看到。
func (s *Server) userProductsPublic(w http.ResponseWriter, _ *http.Request) {
	list, err := s.App.ProductsPublic()
	if err != nil {
		apiErr(w, "读取商品失败", 500)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, p := range list {
		items = append(items, map[string]any{
			"id":          p.ID,
			"name":        p.Name,
			"kind":        p.Kind,
			"price_fen":   p.PriceFen,
			"stock":       p.Stock,
			"token_limit": p.TokenLimit,
			"expire_days": p.ExpireDays,
			"tier_mask":   p.TierMask,
			"sold":        p.Sold,
			// remark 是管理员在后台填的商品描述（2026-12-04）。
			// 用户端展示什么渠道、什么卖点，一律由这里给，
			// **前端不硬编码任何渠道名或话术**——渠道会变，
			// 写死在前端等于每次换渠道都要改代码 + 清缓存。
			"remark": p.Remark,
			// sold_out 是给前端的显式信号：让它不必依赖「stock==0」这个
			// 隐含约定。约定写在前端，将来后端改口径就悄悄失效；
			// 写成一个字段，两边改起来都看得见。
			"sold_out": p.Stock <= 0,
		})
	}
	apiOK(w, map[string]any{"items": items})
}
