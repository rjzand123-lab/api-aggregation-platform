// Trae 活动折扣（activity_discount）→ 促销徽标判定（2026-12-23）。
// 对齐 dsh-connect-trae 的 selectTraePromoBadge 语义：按当前时钟判定，
// 返回「5 折 / 闲时 5 折 / 限时 5 折」这类徽标；上游说没打折就不给。
package app

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// traeActivityBadge 从一个模型的 activity_discount 算当前生效的徽标（空串=无）。
func traeActivityBadge(activity map[string]any, now time.Time) string {
	if activity == nil {
		return ""
	}
	if on, _ := activity["enable"].(bool); !on {
		return ""
	}
	data, _ := activity["data"].(map[string]any)
	if data == nil {
		return ""
	}
	kind := traePromoKind(activity, data)
	cur, _ := data["current"].(map[string]any)
	curType := strings.TrimSpace(strOf(cur, "discount_type"))
	if cur != nil && (curType == "" || !strings.EqualFold(curType, "none")) {
		if pct, ok := traePromoPercent(cur); ok {
			return traePromoText(kind, pct)
		}
	}
	if kind == "offPeak" {
		off, _ := data["off_peak"].(map[string]any)
		if traePromoWindowRunning(off, now) {
			if pct, ok := traePromoPercent(off); ok {
				return traePromoText(kind, pct)
			}
		}
	}
	return ""
}

// traePromoKind 促销种类：subKey / discount_type 的机器名决定话术。
func traePromoKind(activity, data map[string]any) string {
	key := strings.ToLower(strOf(activity, "subKey"))
	if strings.Contains(key, "off_peak") {
		return "offPeak"
	}
	if strings.Contains(key, "subsidy") {
		return "subsidy"
	}
	if strings.Contains(key, "limited") {
		return "limited"
	}
	cur, _ := data["current"].(map[string]any)
	t := strings.ToLower(strOf(cur, "discount_type"))
	if strings.Contains(t, "off") {
		return "offPeak"
	}
	if strings.Contains(t, "limited") {
		return "limited"
	}
	return "subsidy"
}

// traePromoPercent 折扣百分比（50 表示 5 折）；没有有效折扣返回 false。
func traePromoPercent(price map[string]any) (float64, bool) {
	if price == nil {
		return 0, false
	}
	if p := traeRateNumber(price["discount"]); p != nil && *p > 0 && *p < 100 {
		return math.Round(*p), true
	}
	before := traeRateNumber(price["before_consumption_rate"])
	rate := traeRateNumber(price["consumption_rate"])
	if rate == nil {
		rate = traeRateNumber(price["after_consumption_rate"])
	}
	if before == nil || rate == nil || *before <= 0 || *rate >= *before || *rate <= 0 {
		return 0, false
	}
	return math.Round(*rate / *before * 100), true
}

// traePromoText 徽标文案：折数按中国价签习惯（5 / 2.5）。
func traePromoText(kind string, pct float64) string {
	zhe := math.Round(pct*10) / 100
	s := strconv.FormatFloat(zhe, 'f', -1, 64)
	switch kind {
	case "limited":
		return "限时 " + s + " 折"
	case "offPeak":
		return "闲时 " + s + " 折"
	default:
		return s + " 折"
	}
}

// traePromoWindowRunning off_peak.time_windows 是否覆盖此刻（含时区回退）。
func traePromoWindowRunning(off map[string]any, now time.Time) bool {
	if off == nil {
		return false
	}
	wins, _ := off["time_windows"].([]any)
	if len(wins) == 0 {
		return false
	}
	loc, err := time.LoadLocation(strings.TrimSpace(strOf(off, "time_zone")))
	if err != nil || loc == nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	t := now.In(loc)
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	mins := t.Hour()*60 + t.Minute()
	for _, raw := range wins {
		w, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		dayOK := false
		if days, ok := w["weekdays"].([]any); ok {
			for _, d := range days {
				if f, ok := toFloat(d); ok && int(f) == wd {
					dayOK = true
					break
				}
			}
		}
		st, _ := toFloat(w["start_minute"])
		en, _ := toFloat(w["end_minute"])
		if dayOK && mins >= int(st) && mins < int(en) {
			return true
		}
	}
	return false
}
