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
	// 企业号（仅国区）走单周期额度接口；此处按个人号逻辑处理，企业号走同一路径
	//
	// 过滤字段名必须是 CycleEndTimeRange*（周期结束时间）。
	// 早前写成 PackageEndTimeRange*，而上游的套餐记录里**没有 PackageEndTime 字段**
	// ——名字对不上时上游不报错，直接回 0 条（HTTP 200 + TotalCount=0），
	// 于是前端永远显示"剩余 0"。这是"积分逻辑不对"的真实原因之一。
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
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return WorkBuddyCreditsResult{Error: "响应不是 JSON"}
	}
	if code := intOf(j, "code"); code != 0 {
		msg := strOf(j, "msg")
		if msg == "" {
			msg = "HTTP " + Itoa(res.HTTP)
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
		// 字段名必须对齐上游真实返回（2026-11 实测）：
		//   PackageName        套餐名（"Free Plan Subscription"）—— 不是 Name
		//   CycleCapacitySize  本周期总额度
		//   CycleCapacityRemain 本周期剩余（与 CapacityRemain 不同：后者是
		//                      "本包总剩余"，跨周期累计，不能用来算本期可用）
		//   CycleEndTime       本周期结束时间 —— 不是 PackageEndTime
		//
		// 早前这里读 Name / PackageEndTime，两者在上游根本不存在（恒为空串），
		// 前端把它们拼进提示时就出现了「1500100100」这类没有分隔的数字乱码。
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
