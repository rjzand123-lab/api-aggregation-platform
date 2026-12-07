// 退款单的查询（只读；2026-12-07）。
//
// 用户端只看自己的（WHERE user_id = ?，归属写进 SQL 而不是「先查再比」），
// 管理端可按状态与订单号筛。两者共用同一份列清单与行映射，
// 免得「列表页看到 3 元、详情页看到 5 元」这种两套投影的经典分裂。
package app

// refundListColumns 退款单的列清单（列名全部别名到 r.*，供联表查询使用）
const refundListColumns = "r.id, r.idem_key, r.out_trade_no, r.user_id, r.batch_id, " +
	"r.paid_fen, r.request_fen, r.consumed_fen, r.refundable_fen, r.approved_fen, r.used_ppm, " +
	"r.reason, r.status, r.calc_state, r.calc_note, r.auditor, r.audit_remark, " +
	"DATE_FORMAT(r.reviewed_at, '%Y-%m-%d %H:%i:%s') AS reviewed_at, " +
	"DATE_FORMAT(r.created_at, '%Y-%m-%d %H:%i:%s') AS created_at"

// refundListJoins 联表：订单（标题/状态）、用户（用户名）、额度批次（剩余额度）
//
// 用 LEFT JOIN 而不是 INNER：退款单必须能单独读出来。批次可能被管理员删掉
// （b.id 匹配不到），订单主体也可能因为历史原因缺行——那正是审核人需要看到
// 的异常，而不是让整条申请从列表里消失。
const refundListJoins = " FROM pay_refunds r" +
	" LEFT JOIN pay_orders o ON o.out_trade_no = r.out_trade_no" +
	" LEFT JOIN users u ON u.id = r.user_id" +
	" LEFT JOIN user_extra_grant_batches b ON b.id = r.batch_id"

// refundListExtras 联表带出的展示列
const refundListExtras = ", COALESCE(o.subject, '') AS subject, " +
	"COALESCE(o.status, '') AS order_status, COALESCE(u.username, '') AS username, " +
	"COALESCE(b.token_limit, 0) AS batch_limit, COALESCE(b.token_used, 0) AS batch_used, " +
	"GREATEST(COALESCE(b.token_limit, 0) - COALESCE(b.token_used, 0), 0) AS batch_remain, " +
	"DATE_FORMAT(b.expire_at, '%Y-%m-%d %H:%i:%s') AS batch_expire, " +
	"COALESCE(b.enabled, 0) AS batch_on"

// refundFromRow 行 → PayRefund
func refundFromRow(row map[string]any) *PayRefund {
	if row == nil {
		return nil
	}
	return &PayRefund{
		ID:            int64(intOf(row, "id")),
		IdemKey:       strOf(row, "idem_key"),
		OutTradeNo:    strOf(row, "out_trade_no"),
		UserID:        intOf(row, "user_id"),
		BatchID:       intOf(row, "batch_id"),
		PaidFen:       intOf(row, "paid_fen"),
		RequestFen:    intOf(row, "request_fen"),
		ConsumedFen:   intOf(row, "consumed_fen"),
		RefundableFen: intOf(row, "refundable_fen"),
		ApprovedFen:   intOf(row, "approved_fen"),
		UsedPPM:       intOf(row, "used_ppm"),
		Reason:        strOf(row, "reason"),
		Status:        strOf(row, "status"),
		CalcState:     strOf(row, "calc_state"),
		CalcNote:      strOf(row, "calc_note"),
		Auditor:       strOf(row, "auditor"),
		AuditRemark:   strOf(row, "audit_remark"),
		ReviewedAt:    strOf(row, "reviewed_at"),
		CreatedAt:     strOf(row, "created_at"),
		Subject:       strOf(row, "subject"),
		OrderStatus:   strOf(row, "order_status"),
		Username:      strOf(row, "username"),
		BatchLimit:    int64Of(row, "batch_limit"),
		BatchUsed:     int64Of(row, "batch_used"),
		BatchRemain:   int64Of(row, "batch_remain"),
		BatchExpire:   strOf(row, "batch_expire"),
		BatchOn:       intOf(row, "batch_on"),
	}
}

// refundByID 按 id 读一条（不存在返回 nil）
func (a *App) refundByID(id int64) *PayRefund {
	if a == nil || a.DB == nil || id <= 0 {
		return nil
	}
	row, err := a.DB.QueryRow("SELECT "+refundListColumns+refundListExtras+
		refundListJoins+" WHERE r.id = ? LIMIT 1", id)
	if err != nil {
		return nil
	}
	return refundFromRow(row)
}

// refundActiveOf 该订单当前「活着的」退款申请（PENDING / APPROVED）
//
// 幂等判据就是它：有 PENDING → 重复申请直接返回这一条；有 APPROVED →
// 订单此时已是 REFUNDED，申请会在状态校验处被拦下，这里兜住并发窗口。
// REJECTED 不算活着：政策允许被拒后再次申请（会生成新的 idem_key）。
func (a *App) refundActiveOf(outTradeNo string) *PayRefund {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return nil
	}
	row, err := a.DB.QueryRow("SELECT "+refundListColumns+refundListExtras+refundListJoins+
		" WHERE r.out_trade_no = ? AND r.status IN (?, ?) ORDER BY r.id DESC LIMIT 1",
		outTradeNo, RefundStatusPending, RefundStatusApproved)
	if err != nil {
		return nil
	}
	return refundFromRow(row)
}

// refundCountOf 该订单已有多少条申请（含被拒绝的），用于生成幂等键的「第几代」
//
// 查库失败返回 0 而不是报错：0 只会让幂等键退化成第 0 代，
// 而唯一索引仍然挡住并发重复；报错则会让「申请」这个动作直接失败。
func (a *App) refundCountOf(outTradeNo string) int {
	if a == nil || a.DB == nil || outTradeNo == "" {
		return 0
	}
	row, err := a.DB.QueryRow("SELECT COUNT(*) AS c FROM pay_refunds WHERE out_trade_no = ?", outTradeNo)
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "c")
}

// RefundListForUser 用户端：我的退款申请（分页）
func (a *App) RefundListForUser(userID, page, per int) ([]*PayRefund, int, error) {
	if a == nil || a.DB == nil || userID <= 0 {
		return nil, 0, nil
	}
	page, per = normalizeRefundPage(page, per)
	row, err := a.DB.QueryRow("SELECT COUNT(*) AS c FROM pay_refunds WHERE user_id = ?", userID)
	if err != nil {
		return nil, 0, err
	}
	total := intOf(row, "c")
	rows, err := a.DB.Query("SELECT "+refundListColumns+refundListExtras+refundListJoins+
		" WHERE r.user_id = ? ORDER BY r.id DESC LIMIT ? OFFSET ?",
		userID, per, (page-1)*per)
	if err != nil {
		return nil, 0, err
	}
	return refundRows(rows), total, nil
}

// normalizeRefundPage 分页参数收口（page≥1，per 落在 1..100）
func normalizeRefundPage(page, per int) (int, int) {
	if page < 1 {
		page = 1
	}
	if per <= 0 {
		per = 20
	}
	if per > 100 {
		per = 100
	}
	return page, per
}

// refundRows 批量行映射
func refundRows(rows []map[string]any) []*PayRefund {
	out := make([]*PayRefund, 0, len(rows))
	for _, row := range rows {
		if r := refundFromRow(row); r != nil {
			out = append(out, r)
		}
	}
	return out
}
