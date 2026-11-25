// 本文件由 adminredeem.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminRedeemRedeemDelete redeem_delete 路由分支（从 adminRedeem 拆出）
func (s *Server) adminRedeemRedeemDelete(w http.ResponseWriter, r *http.Request) {
	// 批量删除卡密记录（2026-11-24）
	//
	// 语义（按需求）：
	//   · **未使用**（status=0）→ 真正删除记录（库存占用清理）
	//   · **已使用**（status=1）→ 只删记录，**绝不回退用户余额**
	//   · 已作废（status=2）→ 同未使用，真删
	//
	// 为什么已用也不回退：卡密兑换时已经写了 balance_logs 流水并加过余额，
	// 那是真实发生的资金变动。删除卡密只是清理「这条库存记录」，
	// 把它当作退款会让账目与流水对不上（用户白拿钱）。
	// 需求原话：「被使用的就不给他回退掉，因为本身就是为了清理库存占用」。
	//
	// 参数 ids 为 id 数组；单条删除也走这里（前端统一调用）。
	body, _ := decodeJSONBody(r)
	rawIDs, _ := body["ids"].([]any)
	ids := make([]int, 0, len(rawIDs))
	for _, v := range rawIDs {
		if n := intOfAny(map[string]any{"v": v}, "v"); n > 0 {
			ids = append(ids, n)
		}
	}
	if len(ids) == 0 {
		apiErr(w, "请选择要删除的卡密", 400)
		return
	}
	// 上限保护：一次最多 500 条，避免误传超大数组把连接占死
	if len(ids) > 500 {
		apiErr(w, "一次最多删除 500 条", 400)
		return
	}
	// 逐条统计（用于回显「删了几条、其中几条已用」），并参数化拼接 IN
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	// 先数一下将要删掉多少已使用的（仅用于返回信息，不影响行为）
	usedCnt := 0
	if row, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM redeem_codes WHERE status = 1 AND id IN ("+
			strings.Join(placeholders, ",")+")", args...); err == nil {
		usedCnt = intOfAny(row, "c")
	}
	res, _, err := s.App.DB.Exec(
		"DELETE FROM redeem_codes WHERE id IN ("+strings.Join(placeholders, ",")+")", args...)
	if err != nil {
		apiErr(w, "删除失败", 500)
		return
	}
	apiOK(w, map[string]any{
		"deleted": res,
		"used":    usedCnt,
		"note":    "已使用的卡密仅删除记录，余额与流水不回退",
	})
}
