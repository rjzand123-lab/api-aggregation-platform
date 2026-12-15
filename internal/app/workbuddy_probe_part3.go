// 本文件由 workbuddy_probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// WorkBuddyFetchCredits 查询积分余额
//
// 信封是多层嵌套：data.Response.Data.Accounts。
// 每个套餐的剩余额度必须**逐个 clamp 后再相加**——先加总再 clamp 会让一个异常负值
// 扣掉别家的额度（上游偶发 CycleCapacityRemain > CycleCapacitySize，历史实测踩过）。
func (a *App) WorkBuddyFetchCredits(plainCredential string) WorkBuddyCreditsResult {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return WorkBuddyCreditsResult{Error: "凭据无法解析"}
	}
	// 过滤字段名必须是 CycleEndTimeRange*；写成 PackageEndTimeRange* 上游会静默回 0 条。
	now := time.Now()
	body, _ := json.Marshal(map[string]any{
		"PageNumber":             1,
		"PageSize":               100,
		"ProductCode":            "p_tcaca",
		"Status":                 []int{0, 3},
		"CycleEndTimeRangeBegin": now.Format("2006-01-02 15:04:05"),
		// 窗口取 400 天：覆盖年付套餐，避免到期日较远的套餐被过滤掉
		"CycleEndTimeRangeEnd": now.AddDate(0, 0, 400).Format("2006-01-02 15:04:05"),
	})
	url := workbuddyBillingBase(c.Domain) + "/v2/billing/meter/get-user-resource"
	headers := a.workbuddyBillingHeaders(c)
	res := a.probeHTTP(http.MethodPost, url, headers, body, 20*time.Second)
	if res.Err != nil {
		return WorkBuddyCreditsResult{Error: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return WorkBuddyCreditsResult{Error: "上游 HTTP " + Itoa(res.HTTP)}
	}
	return workbuddyParseCreditBody(res.Body)
}

// workbuddyParseCreditBody 解析计费接口返回，只把 credits 套餐计入对话积分。
// 资源点（CapacityUnit=point）是云服务额度，不能用于对话，单独统计。
func workbuddyParseCreditBody(body []byte) WorkBuddyCreditsResult {
	var j map[string]any
	if json.Unmarshal(body, &j) != nil {
		return WorkBuddyCreditsResult{Error: "响应不是 JSON"}
	}
	if code := intOf(j, "code"); code != 0 {
		msg := strOf(j, "msg")
		if msg == "" {
			msg = "上游返回错误"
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
	creditTotal := 0.0
	resourceTotal := 0.0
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
		unit := strings.ToLower(strings.TrimSpace(strOf(acc, "CapacityUnit")))
		if unit == "" {
			unit = "credits"
		}
		if unit == "credits" {
			total += remain
			creditTotal += size
		} else {
			resourceTotal += remain
		}
		// 字段名对齐上游：PackageName / CycleCapacitySize / CycleCapacityRemain / CycleEndTime。
		name := strOf(acc, "PackageName")
		if name == "" {
			name = strOf(acc, "SubProductName")
		}
		if name == "" {
			name = "套餐"
		}
		accounts = append(accounts, map[string]any{
			"name":     name,
			"capacity": size,
			"remain":   remain,
			"used":     size - remain,
			"end_time": strOf(acc, "CycleEndTime"),
			"unit":     unit,
		})
	}
	msg := "剩余 " + trimNumStr(total)
	if resourceTotal > 0 {
		msg += "（资源点 " + trimNumStr(resourceTotal) + " 不可用于对话）"
	}
	return WorkBuddyCreditsResult{
		OK: true, Total: total, CreditTotal: creditTotal, ResourceTotal: resourceTotal,
		Accounts: accounts, Message: msg,
	}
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
	headers := a.workbuddyBillingHeaders(c)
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
		msg = "HTTP " + Itoa(res.HTTP)
	}
	return WorkBuddyCheckinResult{Message: "签到失败：" + msg}
}

// ---------------------------------------------------------------- 工具
