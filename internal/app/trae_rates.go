// Trae 模型消耗倍率与目录（protocol=trae 专用）。
//
// 倍率是「模型配置注册表」下发的：
//
//	POST {gateway}/api/ide/v1/batch_get_detail_param   （约 1.4MB 响应）
//
// 三个请求头一个都不能少，且失败方式都不直观：
//
//	X-Ide-Token        缺 → 401 + code:1001
//	X-App-Id           缺 → 200 但只剩 1.3KB 空壳（无任何 config）
//	X-Ide-Version-Code 用小值 → 200 但只回 6.5KB 空壳（**静默降级，最坑**）
//
// 所以版本号必须取凭据里的 appVersionCode（= product.json buildId），不能另设魔法值。
//
// 取值路径（display_contact_config 是**字符串化的 JSON**，要先解一层）：
//
//	function_configs[].config_info_list[].config_name                     → 模型 id
//	  display_contact_config.consumption_rate.data.rate                   → 当前倍率
//	  display_contact_config.discount.data.consumption_rate               → 会员价
//	  display_contact_config.activity_discount.data.current.consumption_rate → 活动价
//
// ⚠️ functions 数组长度对上游延迟是非线性的（9 个约 10s，12 个会超时），必须分批。
//
// 目录：Trae 没有公开的 /models 接口。真实目录在桌面端 state.vscdb 的
// model_list_map 里，服务端拿不到；但倍率注册表会返回**该产品全部模型的
// config_name + consumption_rate**，正好可以当目录用。
// 但注册表是「配置注册表」（实测 302 条 config），含 IDE 界面根本不显示的配置项，
// 拿它全量当模型列表会冒出用户没见过的模型名 —— 因此只拿它给**兜底名单**补倍率，
// 不乱扩列表。真实目录请用「上传 models.json」。
//
// 对齐 PHP common/trae-rate.php + trae-catalog.php。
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
type traeRateInfo struct {
	Rate         *float64 `json:"rate"`
	RateDiscount *float64 `json:"rateDiscount"`
	RateActivity *float64 `json:"rateActivity"`
	// 上下文窗口（2026-11-24 新增，2026-11-27 修正取值）
	//
	// 实测 Trae 的 batch_get_detail_param 响应里带 context_window_tokens
	// = {dev: 256000, max: 1000000}。**取 dev 而非 max**——理由与实测数据
	// 见 trae_rates_part2.go 的 traeContextWindow 注释：取 max 会让预算
	// 判定「大请求安全」，实际上游接不住、返回空流、token 记 0。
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
			if rate == nil && rateDiscount == nil && rateActivity == nil && ctxWin == 0 {
				continue
			}
			if prev, exists := out[id]; !exists {
				out[id] = traeRateInfo{Rate: rate, RateDiscount: rateDiscount, RateActivity: rateActivity, ContextWindow: ctxWin}
			} else if prev.ContextWindow == 0 && ctxWin > 0 {
				// 同一模型出现在多个 function 下：补齐窗口信息
				prev.ContextWindow = ctxWin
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
		{"X-Ide-Version-Code", itoa(intOf(c, "appVersionCode"))},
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
