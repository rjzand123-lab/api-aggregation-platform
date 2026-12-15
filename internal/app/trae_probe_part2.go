// 本文件由 trae_probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"math"
	"net/http"
	"time"
)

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
