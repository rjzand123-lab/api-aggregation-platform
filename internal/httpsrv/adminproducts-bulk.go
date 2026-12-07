// 管理端：商品库存的批量调整（route=product_stock_bulk）。
//
// 从 adminproducts.go 拆出（原文件 160 行，加批量后会超 200 目标线）。
// 拆的依据是职责：adminproducts.go 管「单个商品的增删改」，本文件管
// 「整货架的批量动作」，两者的参数校验与风险提示完全不同。
//
// 安全边界：管理端路由已由 handleAdminAPI 统一做鉴权 + CSRF + 方法收口，
// 这里只负责业务参数校验与错误文案；SQL 全部参数化。
package httpsrv

import (
"net/http"
	"aiapigo/internal/app"
)

// productBulkMax 单次批量调整的数量上限
//
// 与单条补货（RESTOCK_MAX = 100000）同一个数：两者都是整数加法，
// 一次改十万以上只可能是多打了几个零。
const productBulkMax = 100000

// adminProductStockBulk 批量补货 / 批量扣减
//
// body: { op: "restock" | "deduct", amount: N }
//
//   restock → 全部商品 stock += N
//   deduct  → 全部商品 stock -= N（不足归零，不会变负数）
//
// ## 为什么 op 必须显式传，不接受「缺省即补货」
//
// 补货与扣减的后果完全相反，方向搞反等于把货架清空。
// 缺省值在「前端漏传字段」时会让扣减变成补货（或反过来），
// 而这种 bug 只有看库存数字才会发现。显式传值，缺失就 400。
//
// ## 为什么扣减要二次确认
//
// 补货可逆（再扣回去），扣减**不可逆**——被扣掉的库存没有任何记录，
// 恢复只能靠管理员记得原来是多少。所以确认放在前端（危险操作弹窗），
// 后端只负责按传入的 op 执行；后端不做「二次确认」，因为它无从判断
// 这次请求是用户点的还是脚本发的。
func (s *Server) adminProductStockBulk(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	op := strOf(body, "op")
	amount := appInt(body, "amount")
	if amount <= 0 {
		apiErr(w, "数量必须是正整数", 400)
		return
	}
	if amount > productBulkMax {
		apiErr(w, "单次批量调整不能超过 "+app.Itoa(productBulkMax), 400)
		return
	}
	var (
		affected int64
		err      error
	)
	switch op {
	case "restock":
		affected, err = s.App.ProductRestockAll(amount)
	case "deduct":
		affected, err = s.App.ProductDeductAll(amount)
	default:
		// 未知 op 直接拒：允许未知值等于允许「一次点击清空货架」
		apiErr(w, "op 只能是 restock 或 deduct", 400)
		return
	}
	if err != nil {
		logErr("admin_products", r, "批量调整库存失败", err)
		apiErr(w, "批量调整失败", 500)
		return
	}
	// 回全站剩余库存合计：前端统计条直接用它，不必再拉一次列表
	apiOK(w, map[string]any{
		"op":        op,
		"amount":    amount,
		"affected":  affected,
		"stock_sum": s.App.ProductStockSum(),
	})
}
