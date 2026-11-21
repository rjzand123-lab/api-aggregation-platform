// WorkBuddy 渠道探活：模型目录、积分、签到（对应 PHP common/workbuddy-credits.php
// + workbuddy-checkin.php + workbuddy-catalog.php）。
package app

import (
	"encoding/json"
	"strconv"
	"net/http"
	"strings"
	"time"
)

// workbuddyBillingBase 计费/积分接口基址
func workbuddyBillingBase(domain string) string {
	if WorkBuddyRegion(domain) == "global" {
		return "https://www.workbuddy.ai"
	}
	return "https://copilot.tencent.com"
}

// workbuddyBillingHeaders 计费接口请求头（含客户端身份块）
func (a *App) workbuddyBillingHeaders(c *WorkBuddyCred) []HeaderKV {
	origin := WorkBuddyOrigin(c.Domain)
	headers := []HeaderKV{
		{"Accept", "application/json, text/plain, */*"},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyClientUA},
		{"X-Product", "SaaS"},
		{"X-IDE-Type", "WorkBuddy"},
		{"X-IDE-Name", "WorkBuddy"},
		{"X-Private-Data", "true"},
		{"x-codebuddy-request", "1"},
		{"Authorization", "Bearer " + c.AccessToken},
		{"X-IDE-Version", workbuddyClientVersion},
		// 空 UA 已在 ForwardOnce 里特殊处理；这里走 probeHTTP 同样需要
		{"User-Agent-Empty", ""},
	}
	// 设备身份：与 chat 路必须是同一份（chat 与 billing 共用，见 relay-device）
	if machine, session := a.relayDeviceWorkBuddy(c.UID); machine != "" && session != "" {
		headers = append(headers,
			HeaderKV{"X-Machine-ID", machine},
			HeaderKV{"X-Session-ID", session})
	}
	if c.UID != "" {
		headers = append(headers, HeaderKV{"X-User-Id", c.UID})
	}
	if c.EnterpriseID != "" {
		headers = append(headers, HeaderKV{"X-Enterprise-Id", c.EnterpriseID})
	}
	if c.Domain != "" {
		headers = append(headers, HeaderKV{"X-Domain", c.Domain})
	}
	return headers
}

// WorkBuddyModelProbe 模型目录探测结果
type WorkBuddyModelProbe struct {
	Models []string
	URL    string
	Error  string
}

// WorkBuddyProbeModels 从 /v3/config 拉模型目录
//
// 注意：旧的 /console/enterprises/personal/models 在国际版 500，国区也非权威；
// /v3/config 才是产品文档与桌面客户端一致的路径。
func (a *App) WorkBuddyProbeModels(plainCredential string) ([]string, string, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return nil, "", "凭据无法解析：需要 accessToken（或完整 JSON）"
	}
	base := WorkBuddyChatBase(c.Domain)
	url := base + "/v3/config"
	headers := a.workbuddyBillingHeaders(c)
	// 去掉空 UA 哨兵，改由 probe 层统一处理
	headers = filterEmptyUA(headers)
	res := a.probeHTTP(http.MethodGet, url, headers, nil, 20*time.Second)
	if res.Err != nil {
		return nil, url, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, url, "上游 HTTP " + itoa(res.HTTP)
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil, url, "响应不是 JSON"
	}
	// 模型目录在 data 或直接在根（不同版本结构略有不同）
	models := extractModelIDs(j)
	if len(models) == 0 {
		return nil, url, "响应中没有模型列表"
	}
	return models, url, ""
}

// WorkBuddyCreditsResult 积分查询结果
type WorkBuddyCreditsResult struct {
	OK       bool
	Total    float64
	Accounts []map[string]any
	Message  string
	Error    string
}

// WorkBuddyFetchCredits 查询积分余额
//
// 信封是多层嵌套：data.Response.Data.Accounts。
// 每个套餐的剩余额度必须**逐个 clamp 后再相加**——先加总再 clamp 会让一个异常负值
// 扣掉别家的额度（PHP 侧踩过这个坑）。
func (a *App) WorkBuddyFetchCredits(plainCredential string) WorkBuddyCreditsResult {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return WorkBuddyCreditsResult{Error: "凭据无法解析"}
	}
	// 企业号（仅国区）走单周期额度接口；此处按个人号逻辑处理，企业号走同一路径
	now := time.Now()
	body, _ := json.Marshal(map[string]any{
		"PageNumber":               1,
		"PageSize":                 100,
		"ProductCode":              "p_tcaca",
		"Status":                   []int{0, 3},
		"PackageEndTimeRangeBegin": now.Format("2006-01-02 15:04:05"),
		"PackageEndTimeRangeEnd":   now.AddDate(0, 0, 37).Format("2006-01-02 15:04:05"),
	})
	url := workbuddyBillingBase(c.Domain) + "/v2/billing/meter/get-user-resource"
	headers := filterEmptyUA(a.workbuddyBillingHeaders(c))
	res := a.probeHTTP(http.MethodPost, url, headers, body, 20*time.Second)
	if res.Err != nil {
		return WorkBuddyCreditsResult{Error: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return WorkBuddyCreditsResult{Error: "上游 HTTP " + itoa(res.HTTP)}
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return WorkBuddyCreditsResult{Error: "响应不是 JSON"}
	}
	if code := intOf(j, "code"); code != 0 {
		msg := strOf(j, "msg")
		if msg == "" {
			msg = "HTTP " + itoa(res.HTTP)
		}
		return WorkBuddyCreditsResult{Error: "上游拒绝：" + msg}
	}
	// 信封：data.Response.Data.Accounts
	data, _ := j["data"].(map[string]any)
	response, _ := data["Response"].(map[string]any)
	inner, _ := response["Data"].(map[string]any)
	rawList, _ := inner["Accounts"].([]any)

	accounts := make([]map[string]any, 0, len(rawList))
	total := 0.0
	for _, item := range rawList {
		acc, ok := item.(map[string]any)
		if !ok {
			continue
		}
		num := func(k string) float64 {
			if v, ok := acc[k]; ok && v != nil {
				return floatOf(acc, k)
			}
			return 0
		}
		size := num("CycleCapacitySize")
		cycleRemain := num("CycleCapacityRemain")
		if size <= 0 {
			continue
		}
		// 逐套餐 clamp 后再相加（关键：避免异常负值扣掉别家额度）
		remain := cycleRemain
		if remain < 0 {
			remain = 0
		}
		if remain > size {
			remain = size
		}
		total += remain
		accounts = append(accounts, map[string]any{
			"name":         strOf(acc, "Name"),
			"capacity":     size,
			"remain":       remain,
			"used":         size - remain,
			"end_time":     strOf(acc, "PackageEndTime"),
		})
	}
	return WorkBuddyCreditsResult{OK: true, Total: total, Accounts: accounts, Message: "剩余 " + trimNumStr(total)}
}

// WorkBuddyCheckinResult 签到结果
type WorkBuddyCheckinResult struct {
	OK      bool
	Status  string // claimed / already / unsupported
	Message string
}

// WorkBuddyCheckin 执行每日签到
func (a *App) WorkBuddyCheckin(plainCredential string) WorkBuddyCheckinResult {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return WorkBuddyCheckinResult{Message: "凭据无法解析"}
	}
	// 企业号不支持签到，直接给确定结论，不打这趟注定失败的请求
	if c.EnterpriseID != "" {
		return WorkBuddyCheckinResult{OK: true, Status: "unsupported", Message: "企业账号不支持每日签到"}
	}
	url := workbuddyBillingBase(c.Domain) + "/v2/billing/meter/daily-checkin"
	headers := filterEmptyUA(a.workbuddyBillingHeaders(c))
	res := a.probeHTTP(http.MethodPost, url, headers, []byte("{}"), 20*time.Second)
	if res.Err != nil {
		return WorkBuddyCheckinResult{Message: "请求失败：" + res.Err.Error()}
	}
	var j map[string]any
	json.Unmarshal(res.Body, &j)
	if res.HTTP >= 200 && res.HTTP < 300 && intOf(j, "code") == 0 {
		return WorkBuddyCheckinResult{OK: true, Status: "claimed", Message: "签到成功"}
	}
	// 10001 通常表示「今天已签」或「无此活动」，按文案区分（不谎报已签）
	msg := strOf(j, "msg")
	if intOf(j, "code") == 10001 {
		if strings.Contains(msg, "已") || strings.Contains(strings.ToLower(msg), "already") {
			return WorkBuddyCheckinResult{OK: true, Status: "already", Message: "今天已经签过到了"}
		}
		return WorkBuddyCheckinResult{OK: true, Status: "unsupported", Message: "该账号无签到活动（" + msg + "）"}
	}
	if msg == "" {
		msg = "HTTP " + itoa(res.HTTP)
	}
	return WorkBuddyCheckinResult{Message: "签到失败：" + msg}
}

// ---------------------------------------------------------------- 工具

// filterEmptyUA 去掉空 UA 哨兵（probeHTTP 与 ForwardOnce 的 UA 处理不同）
func filterEmptyUA(headers []HeaderKV) []HeaderKV {
	out := make([]HeaderKV, 0, len(headers))
	for _, h := range headers {
		if h.Name == "User-Agent-Empty" {
			continue
		}
		out = append(out, h)
	}
	return out
}

// extractModelIDs 从响应里提取模型 ID 列表（兼容多种嵌套）
func extractModelIDs(root map[string]any) []string {
	var out []string
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 6 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					if id := modelIDOf(m); id != "" {
						out = append(out, id)
						continue
					}
				}
				walk(item, depth+1)
			}
		case map[string]any:
			if id := modelIDOf(x); id != "" && depth > 0 {
				out = append(out, id)
				return
			}
			for _, val := range x {
				walk(val, depth+1)
			}
		}
	}
	walk(root, 0)
	// 去重保序
	seen := map[string]bool{}
	uniq := make([]string, 0, len(out))
	for _, id := range out {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	return uniq
}

// modelIDOf 从模型对象里取 ID
func modelIDOf(m map[string]any) string {
	for _, k := range []string{"modelId", "model_id", "id", "model", "name"} {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}


// trimNumStr 浮点转字符串（去掉多余小数位）
func trimNumStr(f float64) string {
	if f == float64(int(f)) {
		return itoa(int(f))
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}
