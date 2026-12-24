// Qoder 账号侧：额度查询（protocol=qoder）。
//
// 额度接口走 OpenAPI 平面（普通 Bearer）：/api/v2/quota/usage。
// 口径对齐插件：主额度 + 加油包合并为 used/total，total==0 视为不限量；
// 占比 = used/total。企业账号返回提示不展示数字。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// qoderCreditsShape 额度归一结果
type qoderCreditsShape struct {
	Source     string
	Used       *float64
	Total      *float64
	Remaining  *float64
	Percentage *float64
	Unlimited  bool
	Message    string
}

// qoderAccountHeaders 账号侧请求头（普通 Bearer）
func qoderAccountHeaders(token string) []HeaderKV {
	return []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + token},
		{"Cosy-ClientType", QoderClientType},
		{"User-Agent", "qoder/" + QoderVersion},
	}
}

// qoderNumPtr 宽松取数字指针；取不到返回 nil
func qoderNumPtr(v any) *float64 {
	if v == nil {
		return nil
	}
	if f, ok := qoderNum(v); ok {
		return &f
	}
	return nil
}

// qoderSumPtr 两个可能为 nil 的数相加；都为 nil 返回 nil
func qoderSumPtr(a, b *float64) *float64 {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	f := *a + *b
	return &f
}

// qoderShapeUsage 解析 /api/v2/quota/usage 的响应（兼容 userQuota / addOnQuota 壳）
func qoderShapeUsage(doc map[string]any) (qoderCreditsShape, bool) {
	if doc == nil {
		return qoderCreditsShape{}, false
	}
	if strOf(doc, "displayMode") == "enterprise" {
		return qoderCreditsShape{Source: "account-usage", Message: "企业账号额度需在 Qoder 控制台查看"}, false
	}
	usage, ok := doc["qoderUsage"].(map[string]any)
	if !ok || usage == nil {
		// 直接给 quota 形状的兜底
		if _, ok := doc["used"]; !ok {
			if _, ok2 := doc["total"]; !ok2 {
				return qoderCreditsShape{}, false
			}
		}
		usage = doc
	}
	user, _ := usage["userQuota"].(map[string]any)
	addOn, _ := usage["addOnQuota"].(map[string]any)
	if user == nil {
		user = usage
	}
	if addOn == nil {
		addOn = map[string]any{}
	}
	used := qoderSumPtr(qoderNumPtr(user["used"]), qoderNumPtr(addOn["used"]))
	total := qoderSumPtr(qoderNumPtr(user["total"]), qoderNumPtr(addOn["total"]))
	out := qoderCreditsShape{Source: "account-usage", Used: used, Total: total}
	if total != nil && used != nil && *total > 0 {
		p := *used / *total
		out.Percentage = &p
	}
	if total != nil && used != nil {
		r := *total - *used
		if r < 0 {
			r = 0
		}
		out.Remaining = &r
	}
	out.Unlimited = total != nil && *total == 0
	return out, true
}

// QoderFetchCredits 查 Qoder 账号额度（必要时先续期）
func (a *App) QoderFetchCredits(plain string, keyID int) RelayCreditsResult {
	c := a.QoderResolveCredential(plain, keyID)
	if c == nil {
		return RelayCreditsResult{Error: "Qoder 凭据无法解析，请重新做 PAT 登录或网页授权"}
	}
	if c.Token == "" {
		return RelayCreditsResult{Error: "Qoder 凭据缺少 token"}
	}
	url := qoderOpenAPIBase(QoderRegion(c)) + QoderOpenAPIUsagePath
	res := a.probeHTTP("GET", url, qoderAccountHeaders(c.Token), nil, 20*time.Second)
	if res.Err != nil {
		return RelayCreditsResult{Error: "连接 Qoder 额度接口失败：" + res.Err.Error()}
	}
	if res.HTTP == 401 || res.HTTP == 403 {
		return RelayCreditsResult{Error: "Qoder 凭据已失效（HTTP " + Itoa(res.HTTP) + "），请重新登录"}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return RelayCreditsResult{Error: "Qoder 额度接口返回 HTTP " + Itoa(res.HTTP)}
	}
	var doc map[string]any
	if json.Unmarshal(res.Body, &doc) != nil || doc == nil {
		return RelayCreditsResult{Error: "Qoder 额度响应无法解析"}
	}
	shape, ok := qoderShapeUsage(doc)
	if !ok {
		msg := shape.Message
		if msg == "" {
			msg = "Qoder 额度响应缺少字段"
		}
		return RelayCreditsResult{Error: msg}
	}
	out := RelayCreditsResult{OK: true, Message: shape.Message}
	if shape.Unlimited {
		out.Total = nil
		if shape.Used != nil {
			out.Consumed = shape.Used
		}
		return out
	}
	if shape.Total != nil {
		out.Total = shape.Total
	}
	if shape.Used != nil {
		out.Consumed = shape.Used
	}
	if shape.Remaining != nil {
		out.Remain = *shape.Remaining
	}
	if shape.Percentage != nil {
		p := *shape.Percentage
		out.Ratio = &p
	}
	return out
}

// QoderClaimCampaign Qoder 每日活动领取（签到）
//
// Qoder 的「签到」是领取每日活动奖励（POST claim），语义与 trae/workbuddy 同类。
// 这里实现最小可用：查活动列表，命中可领取项就领，结果归一成 RelayCheckinResult。
func (a *App) QoderClaimCampaign(plain string, keyID int) RelayCheckinResult {
	c := a.QoderResolveCredential(plain, keyID)
	if c == nil {
		return RelayCheckinResult{State: "failed", Message: "Qoder 凭据无法解析"}
	}
	url := qoderOpenAPIBase(QoderRegion(c)) + "/sash/api/v1/me/campaigns"
	headers := qoderAccountHeaders(c.Token)
	headers = append(headers, HeaderKV{"Cosy-ClientType", "10"})
	res := a.probeHTTP("GET", url, headers, nil, 20*time.Second)
	if res.Err != nil {
		return RelayCheckinResult{State: "failed", Message: "连接 Qoder 活动接口失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return RelayCheckinResult{State: "failed", Message: "Qoder 活动接口返回 HTTP " + Itoa(res.HTTP)}
	}
	var doc any
	if json.Unmarshal(res.Body, &doc) != nil {
		return RelayCheckinResult{State: "failed", Message: "Qoder 活动响应无法解析"}
	}
	claimID, state := qoderFindClaimableCampaign(doc)
	if claimID == "" {
		return RelayCheckinResult{State: "already", Message: "今日无待领取的 Qoder 活动"}
	}
	claimURL := qoderOpenAPIBase(QoderRegion(c)) + "/sash/api/v1/me/campaigns/" + claimID + "/claim"
	reqBody, _ := json.Marshal(map[string]any{})
	res2 := a.probeHTTP("POST", claimURL, headers, reqBody, 20*time.Second)
	if res2.Err != nil {
		return RelayCheckinResult{State: "failed", Message: "领取 Qoder 活动失败：" + res2.Err.Error()}
	}
	if res2.HTTP < 200 || res2.HTTP >= 300 {
		return RelayCheckinResult{State: "failed", Message: "领取 Qoder 活动返回 HTTP " + Itoa(res2.HTTP)}
	}
	_ = state
	return RelayCheckinResult{State: "success", Message: "已领取 Qoder 每日活动奖励"}
}

// qoderFindClaimableCampaign 在活动列表里找可领取项，返回 (id, state)
func qoderFindClaimableCampaign(doc any) (string, string) {
	var out []map[string]any
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 4 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					out = append(out, m)
				} else {
					walk(item, depth+1)
				}
			}
		case map[string]any:
			for _, k := range []string{"data", "result", "list", "items", "campaigns"} {
				if inner, ok := x[k]; ok {
					walk(inner, depth+1)
				}
			}
			if _, ok := x["id"]; ok {
				out = append(out, x)
			}
		}
	}
	walk(doc, 0)
	for _, m := range out {
		id := strings.TrimSpace(strOf(m, "id"))
		state := strings.ToLower(strings.TrimSpace(firstNonEmptyStr(m, "state", "status")))
		if id == "" {
			continue
		}
		if state == "claimable" || state == "claim" || state == "available" || boolOf(m, "claimable") {
			return id, state
		}
	}
	return "", ""
}
