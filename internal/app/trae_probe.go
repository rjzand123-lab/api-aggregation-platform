// Trae 渠道探活：模型目录、倍率、积分、签到
// （对应 PHP common/trae-catalog.php + trae-rate.php + trae-billing.php）。
package app

import (
	"encoding/json"
	"net/http"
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
		{"X-Ide-Version-Code", itoa(intOf(c, "appVersionCode"))},
		{"User-Agent", "TraeClient/TTNet"},
	}
	function := strings.TrimSpace(strOf(c, "function"))
	// 与聊天请求同一套白名单：目录查询也不能用未开通/被限流的槽位。
	//
	// 曾经只判空：凭据里存着 solo_agent 时这里会拿它去查目录，而该槽位
	// 在本 appId 下要么 2001 未开通、要么 4011 限流，结果就是目录永远查不到，
	// 表现为「探测模型列表失败」——但聊天却能成功（聊天侧已改写成 chat_v3），
	// 两个功能对不上，很难联想到是同一个根因。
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
		return url, "上游 HTTP " + itoa(res.HTTP)
	}
	return url, ""
}

// TraeProbeModels 获取 Trae 模型目录（含倍率）
//
// 对齐 PHP common/trae-catalog.php trae_probe_models：
//  1. 连通性校验（只读、不烧额度）
//  2. 倍率注册表**只用来查倍率**，不当目录用——注册表是配置注册表
//     （实测 302 条 config），包含 IDE 界面根本不显示的配置项，
//     拿它全量当模型列表会冒出用户没见过的模型名
//  3. 用兜底名单 + 注册表里同名模型的倍率组装结果，并明确标注 fallback=true
func (a *App) TraeProbeModels(c map[string]any) TraeModelProbe {
	if msg := TraeCredentialError(c); msg != "" {
		return TraeModelProbe{Error: msg}
	}
	url, errMsg := a.traeProbeEndpoint(c)
	if errMsg != "" {
		return TraeModelProbe{URL: url, Error: errMsg}
	}
	rates := a.TraeFetchRatesMap(c, TraeCatalogFunctions(c))
	models := make([]map[string]any, 0, len(TraeFallbackModels()))
	matched := 0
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
		}
		// 上下文窗口（2026-11-24）：倍率注册表里带 context_window_tokens，
		// 取到就一并下发，供上层自动填 model_meta。
		ctxWin := 0
		if info, ok := rates.Map[id]; ok {
			ctxWin = info.ContextWindow
		}
		models = append(models, map[string]any{
			"id":             id,
			"name":           display,
			"vision":         false,
			"multiplier":     multiplier,
			"rateDiscount":   rateDiscount,
			"rateActivity":   rateActivity,
			"context_window": ctxWin,
		})
	}
	return TraeModelProbe{
		OK:      true,
		URL:     url,
		Models:  models,
		Count:   len(models),
		Matched: matched,
		// 兜底名单只是「参考」，不是该账号的真实目录 —— 必须说清楚，
		// 否则用户会把它当成 IDE 里那份（曾导致「为什么列出的模型我账号里没有」）。
		Message: "这是内置参考名单（" + itoa(len(models)) + " 个，其中 " + itoa(matched) +
			" 个从倍率注册表匹配到倍率），**不一定等于你账号在 IDE 里的目录**；" +
			"要拿到真实目录与档位声明，请上传桌面端的 state.vscdb",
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
