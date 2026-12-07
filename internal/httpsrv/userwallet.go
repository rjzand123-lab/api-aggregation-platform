// 用户端钱包「概览 + 消费统计」数据组装（route=wallet 的公共头部数据）。
//
// 从 userapi.go 拆出：该接口需要按 PHP api/user-routes/wallet.php 的响应契约
// 组装余额、消费统计（累计/今日/本月的金额与 token、未命中/命中缓存/输出三项拆额），
// 以及按天汇总 / 全部明细两种模式的分页数据，塞在路由 switch 里会喧宾夺主。
//
// 契约来源：前端 static/js/user-wallet.js 直接读 data.spent.*、data.days、
// data.granted、data.topped_up、data.page、data.pages —— 少一个字段页面就整片
// 渲染报错（Go 迁移时只返回 {balance, granted_balance, logs}，线上表现为
// "Cannot read properties of undefined (reading 'total')"）。
//
// 关联：internal/app/billingspendparts.go（分项反算）、
// internal/app/balance.go（BillingWallet 赠送过期清零语义）、
// internal/httpsrv/userwalletlogs.go（days/logs 分页查询）。
package httpsrv

import (
	"strconv"
	"strings"
	"time"
)

// walletPerPage 钱包流水分页大小（与 PHP 侧 $per = 20 一致）
const walletPerPage = 20

// walletAggTTL 钱包页「历史累计聚合」的进程内缓存时长（2026-12-07 性能治理）
//
// ## 为什么只缓存聚合、不缓存余额
//
// walletSpent 的 12 个 SUM（实测 116ms）+ BillingSpendPartsTriple 的
// GROUP BY（184ms）合计约 300ms，对一次「打开钱包页」偏重；而它们统计的是
// **历史累计**消费，30 秒的陈旧对用户没有任何可感知影响。
//
// 但 balance/granted/topped_up 来自 BillingWallet，必须保持实时：用户刚充值
// 完或刚扣完费就要看到准确数字，这两类值一旦被缓存，页面会显示「钱没到账」，
// 比慢 300ms 严重得多。所以缓存边界严格画在 spent/spend_tiers 上，
// 见 walletPayload 里两处 L1Get/L1Set 的调用点。
//
// 30 秒的取舍：同一用户连续刷新/切 mode 都命中缓存；正常浏览间隔远超 30 秒，
// 不会出现「看着旧数」的观感问题。也不做主动失效——累计值没有「写路径」，
// 只有新消费产生，让它自然过期最省事，且不会因为漏删键而长期陈旧。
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
		"balance":   w.Balance,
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

// walletSpentCached 带 30 秒进程内缓存的 walletSpent
//
// 键只含 uid，不含 todayStart/monthStart：缓存时长 30 秒，跨天/跨月时那 30 秒
// 里「今日/本月」仍是按上一刻的时间边界算出来的，而金额本身是累计值——
// 把时间边界拼进键会按秒产生新键（同一用户切 mode 也命中不了），
// 白白把缓存打散，收益归零。代价是跨零点后最多 30 秒的「今日」口径滞后，
// 对展示型数据可以接受。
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
