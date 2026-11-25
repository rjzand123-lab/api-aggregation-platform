// 本文件由 trae_probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"math"
	"net/http"
	"time"
)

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
