// 本文件由 adminrelaysources.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"strings"
)

// relayCreditsDoc 状态行 → 前端积分字段（口径与 PHP relay_state_credits 一致）
func relayCreditsDoc(st app.RelayState) map[string]any {
	packages := parsePackages(st.CreditsPackages)
	creditPkgs, resourcePoints, creditRemain, creditTotal := splitCreditPackages(packages)
	remain := floatPtrVal(st.CreditsRemain)
	total := floatPtrVal(st.CreditsTotal)
	if resourcePoints > 0 {
		remain = creditRemain
		total = creditTotal
	}
	return map[string]any{
		"remain":          remain,
		"total":           total,
		"consumed":        floatPtrVal(st.CreditsConsumed),
		"ratio":           floatPtrVal(st.CreditsRatio),
		"at":              int64PtrVal(st.CreditsAt),
		"error":           st.CreditsError,
		"resource_points": resourcePoints,
		// 套餐明细：缓存里存的是 JSON 文本，解析失败时给空数组而不是 null，
		// 前端可直接 pkgs.length 判断有无明细
		"packages": creditPkgs,
	}
}

// splitCreditPackages 把可对话的 credits 套餐与资源点分开。
// 老缓存没有 unit 字段，按名称里的「资源点」兜底识别。
func splitCreditPackages(pkgs []map[string]any) (credits []map[string]any, resourcePoints, creditRemain, creditTotal float64) {
	credits = make([]map[string]any, 0, len(pkgs))
	for _, p := range pkgs {
		unit := strings.ToLower(strings.TrimSpace(strOf(p, "unit")))
		name := strOf(p, "name")
		isPoint := unit == "point" || (unit == "" && strings.Contains(name, "资源点"))
		if isPoint {
			resourcePoints += floatOfAny(p["remain"])
			continue
		}
		credits = append(credits, p)
		creditRemain += floatOfAny(p["remain"])
		creditTotal += floatOfAny(p["capacity"])
	}
	return credits, resourcePoints, creditRemain, creditTotal
}

// parsePackages 套餐明细 JSON → 数组；空/损坏一律返回空数组
func parsePackages(raw string) []map[string]any {
	out := []map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []map[string]any{}
	}
	return out
}

// relayCheckinDoc 状态行 → 前端签到字段（口径与 PHP relay_source_checkin 一致）
//
// 2026-11-27 补上 failures：界面要能回答「重试了几次、还会不会再试」。
// 只给 state/message 时，管理员看到「上次签到失败」却不知道系统有没有
// 在继续尝试、下次什么时候试——于是只能反复手动点，或者以为功能坏了。
func relayCheckinDoc(st app.RelayState) map[string]any {
	// last_date 必须是 null 或字符串：前端拿它和「今天」逐字比对判「今日已签」
	var lastDate any
	if strings.TrimSpace(st.LastCheckinDate) != "" {
		lastDate = st.LastCheckinDate
	}
	return map[string]any{
		"enabled":   st.CheckinEnabled == 1,
		"start":     st.CheckinStart,
		"end":       st.CheckinEnd,
		"next_at":   int64PtrVal(st.NextCheckinAt),
		"last_at":   int64PtrVal(st.LastCheckinAt),
		"last_date": lastDate,
		"state":     st.LastCheckinState,
		"message":   st.LastCheckinMsg,
		// failures 连续失败次数：0=没失败过，>0 表示正在退避重试中
		"failures": st.CheckinFailures,
	}
}

// floatPtrVal 指针解引用，nil 保持 null（前端用 null 判「未知」）
func floatPtrVal(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// int64PtrVal 指针解引用，nil 保持 null
func int64PtrVal(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// round2 保留两位小数（与 PHP round($v, 2) 对齐）
func round2(v float64) float64 {
	return float64(int64(v*100+0.5*signOf(v))) / 100
}

// signOf 取符号（round2 的舍入方向用）
func signOf(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// jsonStrings JSON 数组字符串 → []string（空/损坏返回空切片）
func jsonStrings(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return []string{}
	}
	clean := make([]string, 0, len(out))
	for _, m := range out {
		if strings.TrimSpace(m) != "" {
			clean = append(clean, m)
		}
	}
	return clean
}

// quotaStatusText 额度耗尽状态的可读文案（空串 = 正常）
func quotaStatusText(a *app.App, row map[string]any) string {
	if a == nil || row == nil {
		return ""
	}
	return a.QuotaStatusOf(row)
}
