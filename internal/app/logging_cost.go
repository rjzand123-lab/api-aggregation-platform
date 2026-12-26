// request_logs.cost 的回写（2026-12-05 新增）。
//
// ## 这个文件解决什么
//
// cost 列此前**从未被写入过**：扣费发生在日志之后（余额流水要关联
// request_log_id），而 BillingCharge 拿到的是调用方传的 0，于是
// 每一条日志的 cost 都是列默认值 0.000000。
//
// 实测后果（生产库）：3541 条日志 SUM(cost)=0，而 balance_logs 有
// 22442 笔、合计 -327 元。钱包「消费去向」按档位拆分（billingspendtiers.go
// 的 Base）、按模型算成本全部归零——要按档位定价时没有任何数据可依。
//
// ## 为什么单独成文件
//
// logging_part3.go 已经承载「算价 → 折扣 → 分通道 → 扣款」整条链路，
// 再加一段 SQL 会把它推过 240 行死线。本文件只做一件事，可单独审。
package app

import (
	"context"
	"log"
)

// writeRequestLogCost 把本次请求的**原价**写进 request_logs.cost。
//
// 写原价（cost）而不是实收（charged）：
//
//	cost     这次调用值多少钱  —— 成本追溯、按档位/模型算真实成本
//	charged  这次实际收了多少钱 —— 在 balance_logs 里，不在本列
//
// 两条通道都要写：Token Plan 通道不扣余额，但上游成本照样发生了，
// 不记就看不到「免费额度到底烧了多少钱」。
//
// logID <= 0 时静默返回：日志写入失败（LogRequest 已经 log 过）或
// 调用方没传 id（管理端测试请求不扣费，也不需要 cost）。
//
// 失败只记日志不返回错误：扣费已经发生，cost 只是观测数据，
// 不能因为统计列写失败就让一次成功的请求报错。
func (a *App) writeRequestLogCost(logID int64, cost float64) {
	if a == nil || a.DB == nil || logID <= 0 || cost <= 0 {
		return
	}
	a.StructuredLog(context.Background(), "info", "billing", "request_cost", map[string]any{"request_log_id": logID, "cost": cost})
	if _, _, err := a.DB.Exec(
		"UPDATE request_logs SET cost = ? WHERE id = ?", cost, logID); err != nil {
		log.Printf("[log] request_logs.cost 回写失败 log_id=%d cost=%.6f: %v", logID, cost, err)
	}
}
