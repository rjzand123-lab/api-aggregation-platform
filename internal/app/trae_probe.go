// Trae 渠道探活：模型目录、倍率、积分、签到
// （对应 PHP common/trae-catalog.php + trae-rate.php + trae-billing.php）。
package app

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

// TraeModelProbe 模型目录探测结果
type TraeModelProbe struct {
	OK      bool
	Models  []map[string]any
	URL     string
	Error   string
	Count   int
	Matched int
	Message string
}

// traeProbeEndpoint 连通性校验（只读、不烧额度）
func (a *App) traeProbeEndpoint(c map[string]any) (string, string) {
	gateway := strings.TrimRight(strings.TrimSpace(strOf(c, "gateway")), "/")
	if !traeGatewayAllowed(gateway) {
		return "", "Trae 凭据里的 gateway 不是官方域名，已拒绝"
	}
	url := gateway + "/api/ide/v1/batch_get_detail_param"
	token := strOf(c, "token")
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "*/*"},
		{"X-Ide-Token", token},
		{"X-App-Id", traeAppIDFor(a, c)},
		{"X-Ide-Version-Code", Itoa(intOf(c, "appVersionCode"))},
		{"User-Agent", "TraeClient/TTNet"},
	}
	function := strings.TrimSpace(strOf(c, "function"))
	// 与聊天请求同一套白名单：目录查询也不能用未开通/限流的槽位。
	// 曾只判空：凭据存 solo_agent 时目录永远查不到，而聊天却成功，极难排查。
	if function == "" || !traeIsChatCallableFunction(function) {
		function = traeDefaultFunction
	}
	body, _ := json.Marshal(map[string]any{
		"functions":           []string{function},
		"agent_type":          "",
		"current_config_info": map[string]any{"config_name": "", "is_custom_model": false},
		"mode_type":           0,
	})
	res := a.probeHTTP(http.MethodPost, url, headers, body, 20*time.Second)
	if res.Err != nil {
		return url, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return url, "上游 HTTP " + Itoa(res.HTTP)
	}
	return url, ""
}

// TraeProbeModels 获取 Trae 模型目录（含倍率）
//
// 真实目录优先：注册表里「用户可见聊天模型」直接作为目录（含 4.1 等新模型）；
// 注册表失败/拉空才退回内置兜底名单 + 同名匹配倍率。
func (a *App) TraeProbeModels(c map[string]any) TraeModelProbe {
	if msg := TraeCredentialError(c); msg != "" {
		return TraeModelProbe{Error: msg}
	}
	url, errMsg := a.traeProbeEndpoint(c)
	if errMsg != "" {
		return TraeModelProbe{URL: url, Error: errMsg}
	}
	rates := a.TraeFetchRatesMap(c, TraeCatalogFunctions(c))

	// 真实目录：注册表里「用户可见的聊天模型」
	realIDs := make([]string, 0, len(rates.Map))
	for id, info := range rates.Map {
		if info.Selected {
			realIDs = append(realIDs, id)
		}
	}
	sort.Strings(realIDs)

	models := make([]map[string]any, 0, 32)
	matched := 0
	real := len(realIDs) > 0
	if real {
		for _, id := range realIDs {
			info := rates.Map[id]
			// 显示名优先用内置名单里登记过的（跟上游 config_name 大小写一致时），
			// 否则直接用 id 本身——绝不编造显示名。
			display := id
			for _, pair := range TraeFallbackModels() {
				if pair[0] == id && pair[1] != "" {
					display = pair[1]
					break
				}
			}
			var multiplier, rateDiscount, rateActivity any
			if info.Rate != nil {
				multiplier = *info.Rate
			}
			if info.RateDiscount != nil {
				rateDiscount = *info.RateDiscount
			}
			if info.RateActivity != nil {
				rateActivity = *info.RateActivity
			}
			if info.Rate != nil {
				matched++
			}
			models = append(models, map[string]any{
				"id":             id,
				"name":           display,
				"vision":         false,
				"multiplier":     multiplier,
				"rateDiscount":   rateDiscount,
				"rateActivity":   rateActivity,
				"context_window": info.ContextWindow,
			})
		}
	} else {
		// 兜底：内置名单 + 同名匹配倍率（保持原逻辑）
		for _, pair := range TraeFallbackModels() {
			id, display := pair[0], pair[1]
			var multiplier, rateDiscount, rateActivity any
			if info, ok := rates.Map[id]; ok {
				if info.Rate != nil {
					multiplier = *info.Rate
				}
				if info.RateDiscount != nil {
					rateDiscount = *info.RateDiscount
				}
				if info.RateActivity != nil {
					rateActivity = *info.RateActivity
				}
				if multiplier != nil {
					matched++
				}
				if info.ContextWindow > 0 {
					// 窗口信息在兜底里也一并带出来
					models = append(models, map[string]any{
						"id":             id,
						"name":           display,
						"vision":         false,
						"multiplier":     multiplier,
						"rateDiscount":   rateDiscount,
						"rateActivity":   rateActivity,
						"context_window": info.ContextWindow,
					})
					continue
				}
			}
			models = append(models, map[string]any{
				"id":             id,
				"name":           display,
				"vision":         false,
				"multiplier":     multiplier,
				"rateDiscount":   rateDiscount,
				"rateActivity":   rateActivity,
				"context_window": 0,
			})
		}
	}

	msg := "这是内置参考名单（" + Itoa(len(models)) + " 个，其中 " + Itoa(matched) +
		" 个从倍率注册表匹配到倍率），**不一定等于你账号在 IDE 里的目录**；" +
		"要拿到真实目录与档位声明，请上传桌面端的 state.vscdb"
	if real {
		msg = "已从倍率注册表拿到真实可见目录（" + Itoa(len(models)) + " 个模型）"
	}
	return TraeModelProbe{
		OK:      true,
		URL:     url,
		Models:  models,
		Count:   len(models),
		Matched: matched,
		Message: msg,
	}
}

// TraeCreditsResult 积分查询结果
type TraeCreditsResult struct {
	OK               bool
	Total            *float64
	Consumed         *float64
	Remain           *float64
	Ratio            *float64
	IsCreditsBilling bool
	Message          string
	Error            string
}
