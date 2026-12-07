// 退款审核前的账实对照校验（只记日志，不阻断；2026-12-07）。
//
// ## 为什么要有这一层
//
// 退款金额来自批次自己记的 token_used —— 那是**扣减时**算出的数。
// 如果某次扣减写了一半（改了 token_used 却没改 token_used_hit），
// 或者历史批次被人工改过，比例就会失真，而失真的方向可能是**多退钱**。
//
// request_logs 是另一条独立链路（每次调用一行，含实际 token 量），
// 拿它汇总一遍与「上限 − 剩余」对照，能发现量级级别的账实不符。
//
// ## 为什么只记日志、阈值 1%
//
// 两套口径本来就不可能逐 token 相等：
//   - 批次记的是**计费 token**（已乘跨模型倍率，见 planBilledTokens）
//   - request_logs 是原始 token，这里只能按锚模型口径折算（TokenPlanTokens）
//
// 用户在包内调用了非锚模型时，偏差是**正常的**。所以这个校验只当
// 「值得看一眼」的信号，用它做拒绝依据会误伤真实退款。
//
// 只在校验通过路径跑一次，且失败一律静默（DB 抖动不该挡住人的审核）。
package app

import "log"

// refundSanitySQL 该用户某时间点之后的原始用量汇总
//
// request_logs 没有 user_id，只能经 client_key_id → client_keys.user_id 关联
// （与用户端日志页同一关系）。只统计成功请求：失败的调用不计费。
const refundSanitySQL = "SELECT " +
	"COALESCE(SUM(GREATEST(0, l.prompt_tokens - l.cached_tokens)), 0) AS miss_sum, " +
	"COALESCE(SUM(GREATEST(0, l.cached_tokens)), 0) AS cache_sum, " +
	"COALESCE(SUM(GREATEST(0, l.completion_tokens)), 0) AS out_sum " +
	"FROM request_logs l JOIN client_keys k ON k.id = l.client_key_id " +
	"WHERE k.user_id = ? AND l.status = 1 AND l.created_at >= ?"

// refundSanityCheck 对照「批次记账」与「请求日志汇总」，偏差 >1% 记一条 warning
//
// 只在有批次时跑：没有批次就没有可对照的记账。
func (a *App) refundSanityCheck(r *PayRefund) {
	if a == nil || a.DB == nil || r == nil || r.BatchID <= 0 {
		return
	}
	row, err := a.DB.QueryRow(
		"SELECT DATE_FORMAT(created_at, '%Y-%m-%d %H:%i:%s') AS created_at, "+
			"token_limit, token_used FROM user_extra_grant_batches WHERE id = ?", r.BatchID)
	if err != nil || row == nil {
		return
	}
	since := strOf(row, "created_at")
	if since == "" {
		return
	}
	claimed := int64Of(row, "token_limit") - int64Of(row, "token_used")
	if claimed < 0 {
		claimed = 0
	}
	sum, err := a.DB.QueryRow(refundSanitySQL, r.UserID, since)
	if err != nil || sum == nil {
		return
	}
	// 与 TokenPlanTokens 同一算术：未命中 + 输出 + 缓存（缓存不打折）
	// 走 billing_tokens.go 的合成函数而不是就地写一遍算式：
	// 这条算术全仓只此一份，改（比如缓存系数）时才不会漏掉这里的对照值。
	billed := billTokensFromParts(int64Of(sum, "cache_sum"), int64Of(sum, "miss_sum"), int64Of(sum, "out_sum"))
	base := claimed
	if billed > base {
		base = billed
	}
	if base <= 0 {
		return
	}
	diff := claimed - billed
	if diff < 0 {
		diff = -diff
	}
	// 整数百分比判断（不引浮点）：diff/base > 1% ⇔ diff*100 > base
	if diff*100 > base {
		log.Printf("refund: 账实不符警告 out_trade_no=%s user=%d 批次记账剩余=%d 请求日志折算=%d "+
			"偏差=%d（>1%%，请人工核对后再通过）", r.OutTradeNo, r.UserID, claimed, billed, diff)
	}
}

// refundLikePrefix LIKE 前缀匹配的转义（% _ \ 三个通配符）
//
// 单号里理论上不会出现它们，但管理员可以在搜索框里输 —— 不转义的话
// 输一个 % 就等于「匹配全部」，看起来像查询坏了（与 adminpayorders.go 的
// escapeLike 同一口径，两个包各需一份，不跨包引未导出函数）。
func refundLikePrefix(s string) string {
	out := make([]rune, 0, len(s)+4)
	for _, c := range s {
		switch c {
		case '\\', '%', '_':
			out = append(out, '\\', c)
		default:
			out = append(out, c)
		}
	}
	return string(out) + "%"
}
