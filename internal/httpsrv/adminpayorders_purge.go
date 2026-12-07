// 管理端订单清理：预览统计 + 执行清理（2026-12-06）。
//
// ## 需求
//
// 「新增一个清理功能……要么直接全部清理记录，要么就是把未知状态的给它
// 清理掉，只保留支付的，因为好像我们没有做翻页那一种，导致它的内容会一直
// 堆积无限延伸」
//
// ## 两条入口
//
//	?route=pay_orders_purge&preview=1   只看数字（删多少、留多少），不删任何行
//	?route=pay_orders_purge            按保留天数执行
//	?route=pay_orders_purge&all=1      清空全部未支付（不限时间）
//
// ## 为什么一定要有 preview
//
// 删除不可恢复，而订单表是钱的凭据。一个只有「清理」按钮、不显示
// 「将删除 N 条 / 保留 M 条已支付」的界面，等于让人闭眼按。
// 预览与执行调用**同一个统计函数**（app.PayOrderPurgeStats），
// 所以弹窗上的数字与实际删除量不会对不上。
//
// ## 已支付永不删除
//
// 删除条件收在 app.payOrderPurgeWhere 一处（status <> 'PAID' 且
// deliver_state 为空）。本文件**不允许**自己拼 DELETE 条件——
// 那是绕过唯一保护点最直接的方式。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminPayOrdersPurge 订单清理（preview / 按天数 / 全部未支付）
func (s *Server) adminPayOrdersPurge(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days := s.App.PayOrderRetainDays()
	if v := app.AtoiSafe(q.Get("days")); v > 0 {
		days = app.MinRetainDays()
		if v > app.MaxRetainDays() {
			days = app.MaxRetainDays()
		} else {
			days = v
		}
	}
	all := q.Get("all") == "1"

	// 预览：只算数字，一行都不删
	if q.Get("preview") == "1" {
		stats := s.App.PayOrderPurgeStats(days)
		stats["days"] = days
		stats["mode"] = "preview"
		apiOK(w, stats)
		return
	}

	var (
		deleted int64
		err     error
	)
	if all {
		deleted, err = s.App.PurgePayOrdersAllUnpaid()
	} else {
		deleted, err = s.App.PurgePayOrders(days)
	}
	if err != nil {
		serverErr(w, r, "admin_pay_purge", "清理失败，请稍后重试", err)
		return
	}
	// 订单删掉后，发货记录里对应的行就是孤儿（挡不住任何东西，只会涨）。
	// 放在订单清理之后：先清孤儿会漏掉本轮刚删的那批订单。
	orphans, _ := s.App.PurgePayDeliverOrphans()

	// deleted 与 affected 都给：前端历史上读的是 affected（见 logs_purge 的教训），
	// 新前端读 deleted，两个名字都返回避免「已清理 undefined 条」。
	stats := s.App.PayOrderPurgeStats(days)
	apiOK(w, map[string]any{
		"deleted":        deleted,
		"affected":       deleted,
		"orphan_records": orphans,
		"days":           days,
		"all":            all,
		"mode":           "purge",
		"paid_kept":      stats["paid"],
		"unpaid_left":    stats["unpaid"],
	})
}
