// Trae 模型消耗倍率与目录（protocol=trae 专用）。
//
// 倍率来自 POST {gateway}/api/ide/v1/batch_get_detail_param；三个身份头缺一不可
// （缺 X-App-Id / 版本号偏小都会静默返回空壳，见 wiki 卡片「Trae 协议族」）。
// 目录取值路径与可见性判据同见该卡片；对齐 PHP common/trae-rate.php。
package app

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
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
	Rate          *float64 `json:"rate"`
	RateDiscount  *float64 `json:"rateDiscount"`
	RateActivity  *float64 `json:"rateActivity"`
	Selected      bool     `json:"selected"`
	Functions     []string `json:"functions,omitempty"`
	ContextWindow int      `json:"contextWindow"`
	// Activity 活动折扣原文：促销徽标按渲染时刻判定（对齐插件的 activityDiscount）
	Activity map[string]any `json:"-"`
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
		functionName := strings.TrimSpace(strOf(fn, "function"))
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
				info := traeRateInfo{Rate: rate, RateDiscount: rateDiscount, RateActivity: rateActivity, Selected: selected, ContextWindow: ctxWin, Activity: activity}
				if selected && functionName != "" && traeIsChatCallableFunction(functionName) {
					info.Functions = []string{functionName}
				}
				out[id] = info
			} else {
				// 同一模型出现在多个 function 下：补齐窗口并合并可见性
				if prev.ContextWindow == 0 && ctxWin > 0 {
					prev.ContextWindow = ctxWin
				}
				prev.Selected = prev.Selected || selected
				if selected && functionName != "" && traeIsChatCallableFunction(functionName) {
					seen := false
					for _, f := range prev.Functions {
						if f == functionName {
							seen = true
							break
						}
					}
					if !seen {
						prev.Functions = append(prev.Functions, functionName)
					}
				}
				out[id] = prev
			}
		}
	}
	for id, info := range out {
		if len(info.Functions) > 1 {
			sort.SliceStable(info.Functions, func(i, j int) bool {
				return traeFunctionPriority(info.Functions[i]) < traeFunctionPriority(info.Functions[j])
			})
			out[id] = info
		}
	}
	return out
}

// traeFunctionPriority 槽位在官方 CN 聊天优先级里的位置。
func traeFunctionPriority(name string) int {
	for i, f := range traeChatFunctionFallbacks {
		if f == name {
			return i
		}
	}
	return len(traeChatFunctionFallbacks)
}

// traePreferredFunction 按官方 CN 优先级返回第一个可用聊天槽位。
func traePreferredFunction(functions []string) string {
	best := ""
	bestRank := len(traeChatFunctionFallbacks) + 1
	for _, fn := range functions {
		if !traeIsChatCallableFunction(fn) {
			continue
		}
		rank := traeFunctionPriority(fn)
		if rank < bestRank {
			best, bestRank = fn, rank
		}
	}
	return best
}

// traeModelFunctions 从倍率注册表里查该模型在哪些聊天槽位下可见。
func (a *App) traeModelFunctions(cred map[string]any, model string) []string {
	if a == nil || a.DB == nil || cred == nil || strings.TrimSpace(model) == "" {
		return nil
	}
	res := a.TraeFetchRatesMap(cred, TraeCatalogFunctions(cred))
	if len(res.Map) == 0 {
		return nil
	}
	if info, ok := res.Map[model]; ok && len(info.Functions) > 0 {
		return info.Functions
	}
	for id, info := range res.Map {
		if strings.EqualFold(id, model) && len(info.Functions) > 0 {
			return info.Functions
		}
	}
	return nil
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
		{"X-Ide-Version-Code", Itoa(traeVersionCodeOf(c))},
		{"User-Agent", traeClientUA(c)},
	}
	// 与账号/对话链路同一套设备参数，避免同一账号在两处表现为两台设备
	headers = append(headers, a.traeIdentityHeaders(c)...)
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

// ---- 合并自 trae_rates_part2.go ----

// 本文件由 trae_rates.go 按职责拆分而来（原文件超 200 行硬上限）。

// TraeFetchRatesMap 拉一次倍率注册表（分批，单批失败不影响其它批）
func (a *App) TraeFetchRatesMap(c map[string]any, functions []string) TraeRatesResult {
	gateway := strings.TrimRight(strings.TrimSpace(strOf(c, "gateway")), "/")
	if !traeGatewayAllowed(gateway) {
		return TraeRatesResult{Map: map[string]traeRateInfo{}, Error: "Trae 凭据里的 gateway 不是官方域名，已拒绝"}
	}
	url := gateway + "/api/ide/v1/batch_get_detail_param"
	cleaned := make([]string, 0, len(functions))
	for _, f := range functions {
		if f = strings.TrimSpace(f); f != "" {
			cleaned = append(cleaned, f)
		}
	}
	if len(cleaned) == 0 {
		return TraeRatesResult{Map: map[string]traeRateInfo{}, Error: "没有可查询的 function 槽位", URL: url}
	}
	headers := a.traeRatesHeaders(c)
	out := map[string]traeRateInfo{}
	errs := make([]string, 0, 2)
	for start := 0; start < len(cleaned); start += traeRateChunk {
		end := start + traeRateChunk
		if end > len(cleaned) {
			end = len(cleaned)
		}
		// 响应 ~1.4MB，上游实测 0.4~27s，超时给足
		res := a.probeHTTP(http.MethodPost, url, headers, traeRateBody(cleaned[start:end]), 45*time.Second)
		if res.Err != nil {
			errs = append(errs, "连不上 Trae 网关："+res.Err.Error())
			continue
		}
		if res.HTTP < 200 || res.HTTP >= 300 {
			errs = append(errs, "HTTP "+Itoa(res.HTTP)+"（token 可能已过期）")
			continue
		}
		var doc map[string]any
		if json.Unmarshal(res.Body, &doc) != nil {
			errs = append(errs, "返回的不是 JSON")
			continue
		}
		for id, info := range TraeParseRates(doc) {
			out[id] = info
		}
	}
	errMsg := ""
	if len(out) == 0 && len(errs) > 0 {
		errMsg = strings.Join(uniqueStrings(errs), "；")
	}
	return TraeRatesResult{Map: out, Error: errMsg, URL: url}
}

// uniqueStrings 去重保序
func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// traeCatalogFunctions 要查询的 function 槽位：全部含可见聊天模型的分组（去重）。
//
// 只查 solo_agent/chat_v3/builder_v3 会漏掉 solo_coder 等分组里的模型
// （glm-5、kimi-k2.5、qwen-3.5、DeepSeek-V4-Flash 等实测在聊天槽位可调用）。
func TraeCatalogFunctions(c map[string]any) []string {
	slots := []string{
		"solo_agent", "chat_v3", "builder_v3", "solo_work_lite",
		"solo_agent_remote", "solo_work_remote", "solo_agent_lite", "solo_coder",
		"solo_design_lite", "solo_design_remote",
	}
	if f := strings.TrimSpace(strOf(c, "function")); f != "" {
		slots = append(slots, f)
	}
	return uniqueStrings(slots)
}

// traeContextWindow 从 config 条目取上下文窗口：取 dev 而非 max。
//
// 实测取 max 会让预算判定「大请求安全」→ 上游接不住返回空流（2026-11-27
// 一天 38 条零 token）。真实可用上限就是 dev，详见 wiki 卡片「Trae 协议族」。
func traeContextWindow(entry map[string]any) int {
	cw := mapOfAny(entry["context_window_tokens"])
	if cw == nil {
		return 0
	}
	if n := intOf(cw, "dev"); n > 0 {
		return n
	}
	return intOf(cw, "max")
}
