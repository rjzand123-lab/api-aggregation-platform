// 用户端钱包「概览 + 消费统计」数据组装（route=wallet 的公共头部数据）。
// 契约来源：前端直接读 spent.* / days / granted / topped_up / page / pages，
// 少一个字段整页就渲染报错。分项反算见 billingspendparts.go，赠送过期清零见
// balance.go，分页查询见 userwalletlogs.go。
package httpsrv

import (
	"aiapigo/internal/app"
	"strconv"
	"strings"
	"time"
)

// walletPerPage 钱包流水分页大小（与 PHP 侧 $per = 20 一致）
const walletPerPage = 20

// walletAggTTL 钱包页「历史累计聚合」的进程内缓存时长（2026-12-07 性能治理）。
// 只缓存 spent/spend_tiers（约 300ms 的聚合）——余额必须实时，缓存了就是
// 「钱没到账」。累计值没有写路径，不做主动失效，自然过期最省事。
const walletAggTTL = 30 * time.Second

// walletPayload 组装 route=wallet 的响应数据
//
// mode 只认 "summary"（按天汇总，默认）与 "detail"（全部明细），其余按 summary；
// 前端把用户选择持久化在 localStorage，脏值不应让接口 500。
func (s *Server) walletPayload(uid int, mode string, page int) (map[string]any, error) {
	w := s.App.BillingWallet(uid)
	now := s.App.Now()
	todayStart := now.Format("2006-01-02") + " 00:00:00"
	monthStart := now.Format("2006-01") + "-01 00:00:00"

	spent, err := s.walletSpentCached(uid, todayStart, monthStart)
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"granted":   w.Granted,
		"topped_up": w.ToppedUp,
		"spent":     spent,
		"enforce":   0,
	}
	if s.App.BillingEnforced() {
		out["enforce"] = 1
	}

	// 消费去向：按源档位拆分，回答「钱花在哪一档、有没有跨档加价」。
	// 组装细节见 userwallettier.go（本文件只负责把它挂进响应）。
	//
	// 与 spent 一样是历史累计聚合，同样走 30 秒进程内缓存（键见 walletAggTTL 注释）。
	out["spend_tiers"] = s.walletSpendTiersCached(uid, todayStart, monthStart)

	if mode != "detail" {
		days, page2, pages, err := s.walletDays(uid, page)
		if err != nil {
			return nil, err
		}
		out["days"] = days
		out["page"], out["pages"] = page2, pages
		return out, nil
	}

	logs, page2, pages, err := s.walletLogs(uid, page)
	if err != nil {
		return nil, err
	}
	out["logs"] = logs
	out["page"], out["pages"] = page2, pages
	return out, nil
}

// walletSpentCached 带 30 秒进程内缓存的 walletSpent。键只含 uid，不含时间边界：
// 拼进去会按秒产生新键、把缓存打散，代价只是跨零点后最多 30 秒的今日口径滞后。
func (s *Server) walletSpentCached(uid int, todayStart, monthStart string) (map[string]any, error) {
	key := "wallet:spent:" + strconv.Itoa(uid)
	if v, ok := s.App.L1Get(key); ok {
		if m, ok := v.(map[string]any); ok {
			return m, nil
		}
	}
	m, err := s.walletSpent(uid, todayStart, monthStart)
	if err != nil {
		// 失败不写缓存：一次数据库抖动不该把错误态钉住 30 秒
		return nil, err
	}
	s.App.L1Set(key, m, walletAggTTL)
	return m, nil
}

// walletSpent 消费统计：金额三项 + 分项拆额 + token 合计
//
// 金额来自 balance_logs（type='consume' 的 -amount 求和），token 来自同一批行；
// 「未命中缓存/命中缓存/输出」三项金额无法从流水直接得到，按当前费率反算后
// 等比校准到流水总额（见 app.BillingSpendParts）。
func (s *Server) walletSpent(uid int, todayStart, monthStart string) (map[string]any, error) {
	if s.balanceLogsTable() == "balance_logs_v2" {
		return s.walletSpentV2(uid, todayStart, monthStart)
	}
	row, err := s.App.DB.QueryRow(
		`SELECT COALESCE(SUM(-amount), 0) total,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount ELSE 0 END), 0) today,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount ELSE 0 END), 0) month,
		        COALESCE(SUM(prompt_tokens), 0) total_prompt,
		        COALESCE(SUM(cached_tokens), 0) total_cached,
		        COALESCE(SUM(completion_tokens), 0) total_output,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) today_prompt,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) today_cached,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) today_output,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) month_prompt,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) month_cached,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) month_output
		 FROM balance_logs WHERE user_id = ? AND type = 'consume'`,
		todayStart, monthStart, todayStart, todayStart, todayStart,
		monthStart, monthStart, monthStart, uid)
	if err != nil {
		return nil, err
	}
	if row == nil {
		row = map[string]any{}
	}

	total := moneyOf(row["total"])
	today := moneyOf(row["today"])
	month := moneyOf(row["month"])
	// 三个时间段一次算完：原实现分三次调用，每次都要把 balance_logs
	// 按 (source_id, model) 重新聚合一遍，钱包页因此有三倍开销。
	parts := s.App.BillingSpendPartsTriple(uid, todayStart, monthStart, [3]float64{total, today, month})
	tParts, dParts, mParts := parts[0], parts[1], parts[2]

	return map[string]any{
		"total": total, "today": today, "month": month,
		"total_prompt": intOfAny(row, "total_prompt"),
		"total_cached": intOfAny(row, "total_cached"),
		"total_output": intOfAny(row, "total_output"),
		"today_prompt": intOfAny(row, "today_prompt"),
		"today_cached": intOfAny(row, "today_cached"),
		"today_output": intOfAny(row, "today_output"),
		"month_prompt": intOfAny(row, "month_prompt"),
		"month_cached": intOfAny(row, "month_cached"),
		"month_output": intOfAny(row, "month_output"),

		"total_uncached_cost": tParts[0], "total_hit_cost": tParts[1], "total_output_cost": tParts[2],
		"today_uncached_cost": dParts[0], "today_hit_cost": dParts[1], "today_output_cost": dParts[2],
		"month_uncached_cost": mParts[0], "month_hit_cost": mParts[1], "month_output_cost": mParts[2],
	}, nil
}

// walletPages 按 COUNT 查询算总页数（至少 1 页，与 PHP max(1, ceil(n/per)) 一致）
func (s *Server) walletPages(countSQL string, uid int) (int, error) {
	row, err := s.App.DB.QueryRow(countSQL, uid)
	if err != nil {
		return 0, err
	}
	n := 0
	if row != nil {
		n = intOfAny(row, "c")
	}
	pages := (n + walletPerPage - 1) / walletPerPage
	if pages < 1 {
		pages = 1
	}
	return pages, nil
}

// clampPage 页码夹到 [1, pages]
func clampPage(page, pages int) int {
	if page < 1 {
		return 1
	}
	if page > pages {
		return pages
	}
	return page
}

// moneyOf 数据库金额 → float64
//
// decimal 列经 mydb 以字符串返回（如 "-1.234567"），可能带负号；
// 不能用 floatOfAny——它遇到 '-' 直接跳过符号，会把扣费读成入账。
func moneyOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return f
		}
	case []byte:
		f, err := strconv.ParseFloat(strings.TrimSpace(string(x)), 64)
		if err == nil {
			return f
		}
	}
	return 0
}

// walletDayText DATE() 结果 → "YYYY-MM-DD"
//
// mydb 对 DATE 列返回字符串；[]byte 分支兜住驱动形态变化，
// 避免前端 data-date 变成空串导致「点击查看当天明细」失效。
func walletDayText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

// walletSpentV2 balance_logs_v2 版消费统计：金额列是 µ 元（amount_u），
// 换算成元后响应字段与旧版完全一致（total/today/month + 三项 token）。
func (s *Server) walletSpentV2(uid int, todayStart, monthStart string) (map[string]any, error) {
	row, err := s.App.DB.QueryRow(
		`SELECT COALESCE(SUM(-amount_u), 0) total_u,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount_u ELSE 0 END), 0) today_u,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount_u ELSE 0 END), 0) month_u,
		        COALESCE(SUM(prompt_tokens), 0) total_prompt,
		        COALESCE(SUM(cached_tokens), 0) total_cached,
		        COALESCE(SUM(completion_tokens), 0) total_output,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) today_prompt,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) today_cached,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) today_output,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) month_prompt,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) month_cached,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) month_output
		 FROM balance_logs_v2 WHERE user_id = ? AND type = 'consume'`,
		todayStart, monthStart, todayStart, todayStart, todayStart,
		monthStart, monthStart, monthStart, uid)
	if err != nil {
		return nil, err
	}
	if row == nil {
		row = map[string]any{}
	}
	total := app.MicroYuanFloat(int64OfAny(row, "total_u"))
	today := app.MicroYuanFloat(int64OfAny(row, "today_u"))
	month := app.MicroYuanFloat(int64OfAny(row, "month_u"))
	parts := s.App.BillingSpendPartsTriple(uid, todayStart, monthStart, [3]float64{total, today, month})
	tParts, dParts, mParts := parts[0], parts[1], parts[2]
	return map[string]any{
		"total": total, "today": today, "month": month,
		"total_prompt": intOfAny(row, "total_prompt"), "total_cached": intOfAny(row, "total_cached"), "total_output": intOfAny(row, "total_output"),
		"today_prompt": intOfAny(row, "today_prompt"), "today_cached": intOfAny(row, "today_cached"), "today_output": intOfAny(row, "today_output"),
		"month_prompt": intOfAny(row, "month_prompt"), "month_cached": intOfAny(row, "month_cached"), "month_output": intOfAny(row, "month_output"),
		"total_uncached_cost": tParts[0], "total_hit_cost": tParts[1], "total_output_cost": tParts[2],
		"today_uncached_cost": dParts[0], "today_hit_cost": dParts[1], "today_output_cost": dParts[2],
		"month_uncached_cost": mParts[0], "month_hit_cost": mParts[1], "month_output_cost": mParts[2],
	}, nil
}
