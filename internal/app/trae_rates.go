// Trae 模型消耗倍率与目录（protocol=trae 专用）。
//
// 倍率来自 POST {gateway}/api/ide/v1/batch_get_detail_param；三个身份头缺一不可
// （缺 X-App-Id / 版本号偏小都会静默返回空壳，见 wiki 卡片「Trae 协议族」）。
// 目录取值路径与可见性判据同见该卡片；对齐 PHP common/trae-rate.php。
package app

import (
	"encoding/json"
	"math"
	"strings"
)

// traeRateChunk 单批查询的 function 数上限（实测 12 个会整条请求被上游掐住）
const traeRateChunk = 6

// traeEmbeddedJSON 把「JSON 藏在字符串里」的字段解出来
// （上游 display_contact_config 即此类）
func traeEmbeddedJSON(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return nil
	}
	return m
}

// traeRateNumber 倍率宽容读取：非有限数当缺失，同时容忍数字串
func traeRateNumber(v any) *float64 {
	f, ok := toFloat(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// traeRateInfo 单个模型的倍率信息
//
// Selected=用户可见聊天模型（usage=chat_completion 且开关非关、未隐藏）。
// 注册表里还有大量不可见配置，全量当目录会冒出用户没见过的模型名。
type traeRateInfo struct {
	Rate         *float64 `json:"rate"`
	RateDiscount *float64 `json:"rateDiscount"`
	RateActivity *float64 `json:"rateActivity"`
	Selected     bool     `json:"selected"`
	// 上下文窗口：取 dev 而非 max——取 max 会让预算判定「大请求安全」，
	// 实际上游接不住、返回空流（详见 traeContextWindow）。
	ContextWindow int `json:"contextWindow"`
}

// TraeParseRates 从注册表文档抽出 model_id => 倍率（纯函数，不联网）
//
// 同一模型可能出现在多个 function 下，取值一致；先到先得，避免由遍历顺序决定显示。
func TraeParseRates(doc map[string]any) map[string]traeRateInfo {
	out := map[string]traeRateInfo{}
	configs, _ := doc["function_configs"].([]any)
	for _, rawFn := range configs {
		fn, ok := rawFn.(map[string]any)
		if !ok {
			continue
		}
		list, _ := fn["config_info_list"].([]any)
		for _, rawEntry := range list {
			entry, ok := rawEntry.(map[string]any)
			if !ok {
				continue
			}
			id := strings.TrimSpace(strOf(entry, "config_name"))
			if id == "" {
				continue
			}
			// 可见的聊天模型：usage=chat_completion、开关不为 false、不隐藏。
			// 上游实测：v4-flash 现在 switch=false（已不可选），4.1 为 true。
			selected := strings.ToLower(strings.TrimSpace(strOf(entry, "usage"))) == "chat_completion"
			if sw, ok := entry["config_switch"].(bool); ok && !sw {
				selected = false
			}
			if inv, ok := entry["is_invisible_to_user"].(bool); ok && inv {
				selected = false
			}
			contact := traeEmbeddedJSON(entry["display_contact_config"])
			if contact == nil {
				continue
			}
			rateDoc := traeEmbeddedJSON(contact["consumption_rate"])
			discount := traeEmbeddedJSON(contact["discount"])
			activity := traeEmbeddedJSON(contact["activity_discount"])
			discountData, _ := discount["data"].(map[string]any)
			activityData, _ := activity["data"].(map[string]any)
			activityCurrent, _ := activityData["current"].(map[string]any)

			// 少数模型只有会员折扣、没有 consumption_rate，要退回折扣块里的原价
			var rate *float64
			if rateDoc != nil {
				if inner, ok := rateDoc["data"].(map[string]any); ok {
					rate = traeRateNumber(inner["rate"])
				}
			}
			if rate == nil && discountData != nil {
				rate = traeRateNumber(discountData["original_consumption_rate"])
			}
			if rate == nil && discountData != nil {
				rate = traeRateNumber(discountData["consumption_rate"])
			}
			var rateDiscount, rateActivity *float64
			if discountData != nil {
				rateDiscount = traeRateNumber(discountData["consumption_rate"])
			}
			if activityCurrent != nil {
				rateActivity = traeRateNumber(activityCurrent["consumption_rate"])
			}
			// 上下文窗口（2026-11-24）：即使没有倍率也值得记下来，
			// 因为窗口信息与倍率是独立的两类数据。
			ctxWin := traeContextWindow(entry)
			// 可见聊天模型即使没有倍率/窗口数据也必须保留：上游有 3 个可见模型
			// （glm-4.7-flash / mimo-v2.5 / mimo-v2.5-pro）没有下发倍率，此前被这条
			// 条件误删，表现为「获取的模型列表不完整」。
			if !selected && rate == nil && rateDiscount == nil && rateActivity == nil && ctxWin == 0 {
				continue
			}
			if prev, exists := out[id]; !exists {
				out[id] = traeRateInfo{Rate: rate, RateDiscount: rateDiscount, RateActivity: rateActivity, Selected: selected, ContextWindow: ctxWin}
			} else {
				// 同一模型出现在多个 function 下：补齐窗口并合并可见性
				if prev.ContextWindow == 0 && ctxWin > 0 {
					prev.ContextWindow = ctxWin
				}
				prev.Selected = prev.Selected || selected
				out[id] = prev
			}
		}
	}
	return out
}

// TraeRatesResult 倍率注册表拉取结果
type TraeRatesResult struct {
	Map   map[string]traeRateInfo
	Error string
	URL   string
}

// traeRatesHeaders 倍率注册表请求头（三个身份头缺一不可）
func (a *App) traeRatesHeaders(c map[string]any) []HeaderKV {
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "*/*"},
		{"X-Ide-Token", strOf(c, "token")},
		{"X-App-Id", traeAppIDFor(a, c)},
		{"X-Ide-Version-Code", Itoa(intOf(c, "appVersionCode"))},
		{"User-Agent", "TraeClient/TTNet"},
	}
	// 与账号/对话链路同一份派生设备号，避免同一账号在两处表现为两台设备
	if dev := a.traeDeviceID(c); dev != "" {
		headers = append(headers, HeaderKV{"X-Device-Id", dev})
	}
	return headers
}

// traeRateBody 倍率注册表请求体
func traeRateBody(functions []string) []byte {
	b, _ := json.Marshal(map[string]any{
		"functions":                 functions,
		"agent_type":                "",
		"current_config_info":       map[string]any{"config_name": "", "is_custom_model": false},
		"mode_type":                 0,
		"access_type":               1,
		"ab_force_vids":             "",
		"ab_autotest_advanced_mode": 0,
		"show_custom_model":         true,
	})
	return b
}
