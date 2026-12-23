// Trae 渠道探活：模型目录、倍率、积分、签到
// （对应 PHP common/trae-catalog.php + trae-rate.php + trae-billing.php）。
package app

import (
	"encoding/json"
	"math"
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
		{"X-Ide-Version-Code", Itoa(traeVersionCodeOf(c))},
		{"User-Agent", traeClientUA(c)},
	}
	headers = append(headers, a.traeIdentityHeaders(c)...)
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
// 目录**唯一来源**是倍率注册表里「用户可见的聊天模型」：
// usage=chat_completion 且 config_switch≠false 且 is_invisible_to_user≠true。
// 注册表拉不到就报错，绝不回退硬编码名单——假名单会让人以为上游有、实际没有。
func (a *App) TraeProbeModels(c map[string]any) TraeModelProbe {
	if msg := TraeCredentialError(c); msg != "" {
		return TraeModelProbe{Error: msg}
	}
	url, errMsg := a.traeProbeEndpoint(c)
	if errMsg != "" {
		return TraeModelProbe{URL: url, Error: errMsg}
	}
	rates := a.TraeFetchRatesMap(c, TraeCatalogFunctions(c))

	realIDs := make([]string, 0, len(rates.Map))
	for id, info := range rates.Map {
		if info.Selected {
			realIDs = append(realIDs, id)
		}
	}
	sort.Strings(realIDs)
	if len(realIDs) == 0 {
		return TraeModelProbe{URL: url, Error: "上游倍率注册表没有返回任何可见模型" +
			"（可能是凭据失效、版本号偏小被静默降级，或该账号确实没有可用模型）"}
	}

	models := make([]map[string]any, 0, len(realIDs))
	matched := 0
	for _, id := range realIDs {
		info := rates.Map[id]
		var multiplier, rateDiscount, rateActivity any
		if info.Rate != nil {
			multiplier = *info.Rate
			matched++
		}
		if info.RateDiscount != nil {
			rateDiscount = *info.RateDiscount
		}
		if info.RateActivity != nil {
			rateActivity = *info.RateActivity
		}
		var promos []map[string]any
		if badge := traeActivityBadge(info.Activity, time.Now()); badge != "" {
			promos = []map[string]any{{"badge": badge}}
		}
		models = append(models, map[string]any{
			"id":             id,
			"name":           id,
			"vision":         false,
			"multiplier":     multiplier,
			"rateDiscount":   rateDiscount,
			"rateActivity":   rateActivity,
			"context_window": info.ContextWindow,
			"promos":         promos,
		})
	}
	return TraeModelProbe{
		OK:      true,
		URL:     url,
		Models:  models,
		Count:   len(models),
		Matched: matched,
		Message: "已从倍率注册表拿到真实可见目录（" + Itoa(len(models)) + " 个模型）",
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
	// Packages 额度包明细（Trae 上游的 user_entitlement_pack_list）。
	//
	// 键名与 WorkBuddy / 豆包同一套（name/capacity/remain/used/end_time），
	// 前端才能用同一份渲染，不必按渠道分支。按到期时间升序，
	// 「先到期先烧」是选包的唯一依据。
	Packages []map[string]any
	Message  string
	Error    string
}

// ---- 合并自 trae_probe_part2.go ----

// 本文件由 trae_probe.go 按职责拆分而来（原文件超 200 行硬上限）。

// TraeFetchCredits 查询 Trae 额度：POST ide_user_ent_usage（CN/国际由 TraeAccountBase 决定）。
// 上游只给已用/总额，剩余自减；旧 GET get_user_credit 已废弃。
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
	headers = append(headers, a.traeIdentityHeaders(c)...)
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
		return TraeCreditsResult{Error: "上游 HTTP " + Itoa(res.HTTP) + "（token 可能已过期，请重新上传凭据）"}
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
	// 额度包明细：上游一直在返回（user_entitlement_pack_list），之前整个丢掉了
	// （见 trae_probe_packs.go）。拿不到列表时留空，界面退回「只有合计」的旧样子。
	packs, _ := j["user_entitlement_pack_list"].([]any)
	packages := traePackDocs(packs)
	if len(packages) > 0 {
		msg += "，共 " + Itoa(len(packages)) + " 个额度包"
	}
	return TraeCreditsResult{
		OK:               true,
		Total:            total,
		Consumed:         consumed,
		Remain:           remain,
		Ratio:            TraeNum(summary["consumption_ratio"]),
		IsCreditsBilling: isCreditsBilling,
		Packages:         packages,
		Message:          msg,
	}
}

// TraeCheckinResult 签到结果
type TraeCheckinResult struct {
	OK      bool
	Status  string // claimed / already / disabled / failed
	Message string
}
