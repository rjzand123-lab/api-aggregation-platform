// 管理端商品接口：列表 / 保存 / 删除 / 补货。
//
// 四个 route 共用一个处理器，按 route 分支（与 adminRedeem 同一范式）。
// 分开写四个处理器也可以，但它们共享同一套「参数解析 + 错误文案」的边界，
// 混在一个 switch 里反而让「哪些字段可写」一眼可见。
//
// 安全边界：管理端路由已由 handleAdminAPI 统一做鉴权 + CSRF + 方法收口，
// 这里只负责业务参数校验与错误文案。所有 SQL 都走参数化（mydb 的 expand
// 做字面量转义），不拼字符串。
package httpsrv

import (
	"errors"
	"net/http"

	"aiapigo/internal/app"
)

// adminProducts 管理端商品接口入口（route = products_list / product_save
// / product_delete / product_restock）
func (s *Server) adminProducts(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "products_list":
		s.adminProductsList(w, r)
	case "product_save":
		s.adminProductSave(w, r)
	case "product_delete":
		s.adminProductDelete(w, r)
	case "product_restock":
		s.adminProductRestock(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminProductsList 商品列表（只读）
//
// 返回 items + total：前端列表直接遍历 items，不必再判空。
// 空列表返回 []，不是 null——前端对 null 做 .map 会抛异常。
func (s *Server) adminProductsList(w http.ResponseWriter, _ *http.Request) {
	list, err := s.App.ProductsList()
	if err != nil {
		apiErr(w, "读取商品失败", 500)
		return
	}
	apiOK(w, map[string]any{"items": list, "total": len(list)})
}

// adminProductSave 新建或编辑商品
//
// 前端一次提交全量字段（不做「只发改动字段」的 PATCH 语义）：商品字段少，
// 全量提交让「保存」的语义无歧义，也让后端的校验只有一条路径。
// enabled 也走这里——上下架就是「把 enabled 改成 0/1 再保存」，
// 不额外开一个 product_toggle：两个入口改同一个字段，必然有一处忘记同步。
func (s *Server) adminProductSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	p := app.Product{
		ID:       appInt(body, "id"),
		Name:     strOf(body, "name"),
		Kind:     strOf(body, "kind"),
		PriceFen: appInt(body, "price_fen"),
		// tier_mask 是位掩码，前端可能传数字或字符串，appInt 两种都吃
		TierMask: appInt(body, "tier_mask"),
		// 分项额度三项（2026-12-06）：三项全 0 = 历史商品，发货仍只写单列
		// token_limit。三项非全 0 时业务层会用三项之和覆盖 token_limit
		// （见 app/product_parts.go 的 mirrorTokenLimit），所以这里传的
		// token_limit 只对历史商品有意义。
		TokenLimit: int64(intOfAny(body, "token_limit")),
		TokensHit:  int64(intOfAny(body, "tokens_hit")),
		TokensMiss: int64(intOfAny(body, "tokens_miss")),
		TokensOut:  int64(intOfAny(body, "tokens_out")),
		ExpireDays: appInt(body, "expire_days"),
		Stock:      appInt(body, "stock"),
		Sort:       appInt(body, "sort"),
		Remark:     strOf(body, "remark"),
	}
	// enabled 三态：不带这个字段 = 「本次不指定」（-1），交给业务层决定：
	//
	//	新建 → 上架（否则管理员保存完看不到商品，会以为保存失败）
	//	更新 → 保留库里的原值（编辑弹窗不提交 enabled，不该顺手改上下架）
	//
	// 只有列表页的「上架/下架」按钮会显式带 enabled，语义才明确。
	p.Enabled = -1
	if _, ok := body["enabled"]; ok {
		p.Enabled = appInt(body, "enabled")
	}
	id, err := s.App.ProductSave(p)
	if err != nil {
		s.writeProductErr(w, r, "保存商品失败", err)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

// adminProductDelete 删除商品
func (s *Server) adminProductDelete(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "id")
	if id <= 0 {
		apiErr(w, "缺少商品 id", 400)
		return
	}
	if err := s.App.ProductDelete(id); err != nil {
		s.writeProductErr(w, r, "删除商品失败", err)
		return
	}
	apiOK(w, map[string]any{})
}

// adminProductRestock 补货（stock += add）
//
// 需求方明确要求「手动点补货，不自动补」：自动补货会让库存数字失去意义
// （卖不完就一直有），而库存是限量商品的核心卖点。
//
// 上限 100000：补货是整数加法，一次补几十万只可能是手滑或脚本出错。
func (s *Server) adminProductRestock(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "id")
	add := appInt(body, "add")
	if id <= 0 {
		apiErr(w, "缺少商品 id", 400)
		return
	}
	if add <= 0 {
		apiErr(w, "补货数量必须是正整数", 400)
		return
	}
	if add > 100000 {
		apiErr(w, "单次补货不能超过 100000", 400)
		return
	}
	if _, err := s.App.ProductRestock(id, add); err != nil {
		s.writeProductErr(w, r, "补货失败", err)
		return
	}
	// 回新库存：前端可以直接更新那一行，不必整表刷新
	apiOK(w, map[string]any{"id": id, "stock": s.App.ProductStockAfter(id)})
}

// writeProductErr 商品接口的统一错误出口
//
// 业务错误（售罄 / 不存在 / 参数不合法 / 金额越界）的文案是我们自己写的，
// 原样回显对管理员有价值；其余错误（SQL 失败等）折叠成通用提示，
// 具体原因只进日志——错误串里可能带表名与 SQL 片段。
// 与 userpay.go 对 PayUserError 的处理同一口径。
func (s *Server) writeProductErr(w http.ResponseWriter, r *http.Request, fallback string, err error) {
	var ue *app.PayUserError
	if errors.As(err, &ue) {
		apiErr(w, ue.Msg, 400)
		return
	}
	switch {
	case errors.Is(err, app.ErrProductSoldOut):
		apiErr(w, app.ErrProductSoldOut.Error(), 400)
	case errors.Is(err, app.ErrProductGone):
		apiErr(w, app.ErrProductGone.Error(), 400)
	case errors.Is(err, app.ErrProductBad):
		apiErr(w, app.ErrProductBad.Error(), 400)
	default:
		logErr("admin_products", r, fallback, err)
		apiErr(w, fallback, 500)
	}
}
