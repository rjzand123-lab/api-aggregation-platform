// Qoder 账号侧：额度查询（protocol=qoder）。
//
// 主接口 /sash/api/v2/me/usage（Bearer + ClientType 10），响应
// qoderUsage.{userQuota,addOnQuota,dedicatedResourcePackages}，余额=各包 remaining 之和；
// 旧接口 /api/v2/quota/usage（COSY 签名）作为兜底。
package app

import (
	"encoding/json"
	"strconv"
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
	Packages   []map[string]any
}

// qoderAccountHeaders 账号侧请求头（Bearer + App 身份 ClientType 10）
func qoderAccountHeaders(token string) []HeaderKV {
	return []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + token},
		{"Cosy-ClientType", QoderClientType},
		{"User-Agent", "Qoder"},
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

// qoderUsageField 按多个别名取字段（兼容 camelCase / snake_case）
func qoderUsageField(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// qoderUsageEndText 把到期时间统一成 YYYY-MM-DD（毫秒/秒时间戳或日期字符串）
func qoderUsageEndText(v any) string {
	switch x := v.(type) {
	case float64:
		sec := int64(x)
		if sec > 1e12 {
			sec /= 1000
		}
		if sec > 0 {
			return time.Unix(sec, 0).UTC().Format("2006-01-02")
		}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return ""
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return qoderUsageEndText(float64(n))
		}
		return s
	}
	return ""
}

// qoderUsagePool 把单个额度池（userQuota / addOnQuota / dedicated...）归一为包条目与三值
func qoderUsagePool(name string, m map[string]any, end string) (map[string]any, *float64, *float64, *float64) {
	if m == nil {
		return nil, nil, nil, nil
	}
	total := qoderNumPtr(qoderUsageField(m, "total", "cap", "capacity"))
	used := qoderNumPtr(qoderUsageField(m, "used"))
	rem := qoderNumPtr(qoderUsageField(m, "remaining", "remain"))
	if total == nil && used == nil && rem == nil {
		return nil, nil, nil, nil
	}
	if rem == nil && total != nil && used != nil {
		r := *total - *used
		if r < 0 {
			r = 0
		}
		rem = &r
	}
	if used == nil && total != nil && rem != nil {
		u := *total - *rem
		if u < 0 {
			u = 0
		}
		used = &u
	}
	pkg := map[string]any{"name": name}
	if total != nil {
		pkg["capacity"] = *total
	}
	if rem != nil {
		pkg["remain"] = *rem
	}
	if used != nil {
		pkg["used"] = *used
	}
	if end != "" {
		pkg["end_time"] = end
	}
	return pkg, total, used, rem
}

// qoderShapeUsage 解析 /sash/api/v2/me/usage 的响应（兼容旧 /api/v2/quota/usage 与扁平 used/total）
func qoderShapeUsage(doc map[string]any) (qoderCreditsShape, bool) {
	if doc == nil {
		return qoderCreditsShape{}, false
	}
	if strOf(doc, "displayMode") == "enterprise" {
		return qoderCreditsShape{Source: "account-usage", Message: "企业账号额度需在 Qoder 控制台查看"}, false
	}
	usage, _ := qoderUsageField(doc, "qoderUsage", "qoder_usage").(map[string]any)
	if usage == nil {
		usage = doc
	}
	planEnd := qoderUsageEndText(qoderUsageField(usage, "expiresAt", "expires_at"))
	var pkgs []map[string]any
	var totalSum, usedSum, remSum *float64
	addPool := func(name string, v any, end string) {
		m, _ := v.(map[string]any)
		pkg, t, u, r := qoderUsagePool(name, m, end)
		if pkg == nil {
			return
		}
		pkgs = append(pkgs, pkg)
		totalSum = qoderSumPtr(totalSum, t)
		usedSum = qoderSumPtr(usedSum, u)
		remSum = qoderSumPtr(remSum, r)
	}
	addPool("套餐额度", qoderUsageField(usage, "userQuota", "user_quota"), planEnd)
	addPool("资源包", qoderUsageField(usage, "addOnQuota", "add_on_quota"), "")
	addPool("共享资源包", qoderUsageField(usage, "orgResourcePackage", "org_resource_package"), "")
	if arr, ok := qoderUsageField(usage, "dedicatedResourcePackages", "dedicated_resource_packages").([]any); ok {
		for _, item := range arr {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			name := strOf(m, "name")
			if name == "" {
				name = strOf(m, "id")
			}
			if name == "" {
				name = "专用资源包"
			}
			addPool(name, m, qoderUsageEndText(qoderUsageField(m, "expiresAt", "expires_at")))
		}
	}
	// 单池/旧形状：没有任何具名池时把 usage 本身当一个额度池（含扁平 used/total）
	if len(pkgs) == 0 {
		addPool("额度", usage, "")
	}
	if len(pkgs) == 0 {
		return qoderCreditsShape{}, false
	}
	out := qoderCreditsShape{Source: "account-usage", Used: usedSum, Total: totalSum, Remaining: remSum, Packages: pkgs}
	if totalSum != nil && usedSum != nil && *totalSum > 0 {
		p := *usedSum / *totalSum
		out.Percentage = &p
	}
	return out, true
}

// qoderCreditsFromShape 归一结果 → 统一积分返回结构
func qoderCreditsFromShape(shape qoderCreditsShape) RelayCreditsResult {
	out := RelayCreditsResult{OK: true, Message: shape.Message, Packages: shape.Packages}
	if shape.Unlimited {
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

// QoderFetchCredits 查 Qoder 账号额度（必要时先续期）
func (a *App) QoderFetchCredits(plain string, keyID int) RelayCreditsResult {
	c := a.QoderResolveCredential(plain, keyID)
	if c == nil {
		return RelayCreditsResult{Error: "Qoder 凭据无法解析，请重新做 PAT 登录或网页授权"}
	}
	if c.Token == "" {
		return RelayCreditsResult{Error: "Qoder 凭据缺少 token"}
	}
	reg := QoderRegion(c)
	accKey := RelayAccountKey("qoder", plain)
	var errs []string

	// 主接口：App 账号侧额度（Bearer + ClientType 10）
	url := qoderOpenAPIBase(reg) + QoderOpenAPIUsagePath
	res := a.probeHTTPForAccount("GET", url, qoderAccountHeaders(c.Token), nil, 20*time.Second, accKey)
	if res.Err != nil {
		errs = append(errs, "连接 Qoder 额度接口失败："+res.Err.Error())
	} else if res.HTTP == 401 || res.HTTP == 403 {
		return RelayCreditsResult{Error: "Qoder 凭据已失效（HTTP " + Itoa(res.HTTP) + "），请重新登录"}
	} else if res.HTTP >= 200 && res.HTTP < 300 {
		var doc map[string]any
		if json.Unmarshal(res.Body, &doc) == nil && doc != nil {
			shape, ok := qoderShapeUsage(doc)
			if ok {
				return qoderCreditsFromShape(shape)
			}
			if shape.Message != "" {
				return RelayCreditsResult{Error: shape.Message}
			}
			errs = append(errs, "额度响应缺少额度字段")
		} else {
			errs = append(errs, "额度响应不是 JSON")
		}
	} else {
		errs = append(errs, "额度接口返回 HTTP "+Itoa(res.HTTP))
	}

	// 兜底：COSY 签名的旧额度接口（需要 uid）
	if strings.TrimSpace(c.UID) != "" {
		rawURL := qoderOpenAPIBase(reg) + QoderOpenAPILegacyUsagePath
		if hdr, herr := QoderCOSYHeaders(nil, rawURL, qoderCOSYInputOf(c)); herr == nil {
			hdr = append(hdr, HeaderKV{"Accept", "application/json"}, HeaderKV{"User-Agent", "Qoder"})
			res2 := a.probeHTTPForAccount("GET", rawURL, hdr, nil, 20*time.Second, accKey)
			if res2.Err != nil {
				errs = append(errs, "旧额度接口连不上："+res2.Err.Error())
			} else if res2.HTTP >= 200 && res2.HTTP < 300 {
				var doc map[string]any
				if json.Unmarshal(res2.Body, &doc) == nil && doc != nil {
					if shape, ok := qoderShapeUsage(doc); ok {
						return qoderCreditsFromShape(shape)
					}
				}
				errs = append(errs, "旧额度接口响应缺少额度字段")
			} else {
				errs = append(errs, "旧额度接口返回 HTTP "+Itoa(res2.HTTP))
			}
		}
	}
	if len(errs) == 0 {
		errs = append(errs, "额度查询失败")
	}
	return RelayCreditsResult{Error: strings.Join(errs, " ／ ")}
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
