// Trae 渠道探活：模型目录、倍率、积分、签到
// （对应 PHP common/trae-catalog.php + trae-rate.php + trae-billing.php）。
package app

import (
	"encoding/json"
	"math"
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
		{"X-App-Id", strOf(c, "appId")},
		{"X-Ide-Version-Code", itoa(intOf(c, "appVersionCode"))},
		{"User-Agent", "TraeClient/TTNet"},
	}
	function := strings.TrimSpace(strOf(c, "function"))
	if function == "" {
		function = "solo_agent"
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

// TraeFetchCredits 查询 Trae 额度（剩余积分）
//
// 对齐 PHP common/trae-account.php trae_fetch_credits：
//
//	POST {accountBase}/trae/api/v2/pay/ide_user_ent_usage
//	body {"req_source":1}
//	CN 用 api.trae.cn，国际版用 growsg-normal.trae.ai（由 TraeAccountBase 决定）。
//
// 上游只给「已消耗 / 总额」与消耗比例，**没有 remain 字段**，剩余要自己相减。
// 故意用 POST（不是 GET /api/v1/credit/get_user_credit——那是已废弃的旧端点，
// 打过去只会 404）。
func (a *App) TraeFetchCredits(c map[string]any) TraeCreditsResult {
	base := TraeAccountBase(c)
	if !TraeGatewayAllowed(base) {
		return TraeCreditsResult{Error: "Trae 凭据里的账号网关不是官方域名，已拒绝（安全策略）"}
	}
	token := strOf(c, "token")
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"X-Ide-Token", token},
	}
	if dev := a.traeDeviceID(c); dev != "" {
		headers = append(headers, HeaderKV{"X-Device-Id", dev})
	}
	// req_source：CN=1 / SOLO=2（旧凭据没有该字段时按 product 推导）
	reqSource := 1
	if strOf(c, "product") == "solo" {
		reqSource = 2
	}
	if rs := intOf(c, "reqSource"); rs > 0 {
		reqSource = rs
	}
	body, _ := json.Marshal(map[string]any{"req_source": reqSource})
	res := a.probeHTTP(http.MethodPost, base+"/trae/api/v2/pay/ide_user_ent_usage",
		headers, body, 20*time.Second)
	if res.Err != nil {
		return TraeCreditsResult{Error: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return TraeCreditsResult{Error: "上游 HTTP " + itoa(res.HTTP) + "（token 可能已过期，请重新上传凭据）"}
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return TraeCreditsResult{Error: "响应不是 JSON"}
	}
	summary, _ := j["usage_summary"].(map[string]any)
	total := TraeNum(summary["total_amount"])
	consumed := TraeNum(summary["consumed_amount"])
	if total == nil && consumed == nil {
		return TraeCreditsResult{Error: "额度接口没有返回 usage_summary（该账号可能未开通额度计费）"}
	}
	// 相减会带浮点毛刺，收敛到 2 位（上游本就是两位小数）
	var remain *float64
	if total != nil && consumed != nil {
		v := math.Round((*total-*consumed)*100) / 100
		if v < 0 {
			v = 0
		}
		remain = &v
	}
	isCreditsBilling := false
	if v, ok := j["is_credits_billing"].(bool); ok {
		isCreditsBilling = v
	}
	remainText := "未知"
	if remain != nil {
		remainText = trimNumStr(*remain)
	}
	msg := "剩余 " + remainText
	if total != nil {
		msg += " / 总额 " + trimNumStr(*total)
	}
	if consumed != nil {
		msg += "，已用 " + trimNumStr(*consumed)
	}
	return TraeCreditsResult{
		OK:               true,
		Total:            total,
		Consumed:         consumed,
		Remain:           remain,
		Ratio:            TraeNum(summary["consumption_ratio"]),
		IsCreditsBilling: isCreditsBilling,
		Message:          msg,
	}
}

// TraeCheckinResult 签到结果
type TraeCheckinResult struct {
	OK      bool
	Status  string // claimed / already / disabled / failed
	Message string
}
