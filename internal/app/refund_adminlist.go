// 管理端退款列表（从 refund_list.go 按职责拆出，2026-12-07）。
//
// 拆的理由：refund_list.go 原本同时承担「用户只看自己的」与「管理端按状态筛」
// 两种查询，两者的**安全前提完全不同**——前者靠 WHERE user_id = ? 收口，
// 后者靠路由登记的 ro/非 ro 与参数白名单收口。混在一个文件里，改管理端筛选
// 条件时很容易顺手动到用户端那条 SQL（那是最不该被顺手改的东西）。
package app

import "strings"

// RefundAdminList 管理端：全部退款申请（按状态 / 订单号筛）
//
// status 只接受白名单值（不认识的值当「全部」），单号走前缀匹配 ——
// 与订单列表同一口径（见 adminpayorders.go 的 payOrderFilter）。
// 两处都走参数绑定：status 虽然只有三个合法值，也绝不拼进 SQL。
func (a *App) RefundAdminList(status, q string, page, per int) ([]*PayRefund, int, error) {
	if a == nil || a.DB == nil {
		return nil, 0, nil
	}
	page, per = normalizeRefundPage(page, per)
	where, args := refundAdminFilter(status, q)
	row, err := a.DB.QueryRow("SELECT COUNT(*) AS c FROM pay_refunds r"+where, args...)
	if err != nil {
		return nil, 0, err
	}
	total := intOf(row, "c")
	rows, err := a.DB.Query("SELECT "+refundListColumns+refundListExtras+refundListJoins+where+
		" ORDER BY r.id DESC LIMIT ? OFFSET ?", append(args, per, (page-1)*per)...)
	if err != nil {
		return nil, 0, err
	}
	return refundRows(rows), total, nil
}

// refundAdminFilter 把筛选条件翻成 WHERE 子句（全参数绑定，不拼字符串）
func refundAdminFilter(status, q string) (string, []any) {
	var cond []string
	var args []any
	switch strings.TrimSpace(status) {
	case RefundStatusPending, RefundStatusApproved, RefundStatusRejected:
		cond = append(cond, "r.status = ?")
		args = append(args, strings.TrimSpace(status))
	}
	if kw := strings.TrimSpace(q); kw != "" {
		cond = append(cond, "r.out_trade_no LIKE ?")
		args = append(args, refundLikePrefix(kw))
	}
	if len(cond) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(cond, " AND "), args
}
