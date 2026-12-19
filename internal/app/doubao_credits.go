// 豆包：积分查询（/commerce/benefit_supply/credit 这一组，注意没有 /alice 前缀）。
//
// 实测 2026-12-13：POST + {"need_tasks":true} 即返回 total_credit_num 与可选任务；
// 会员额度走另一组 /alice/commerce/...，本文件只做积分。
package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DoubaoCreditEndpoint = "https://www.doubao.com/commerce/benefit_supply/credit/get_credit_num_optional_tasks"
	doubaoCreditTimeout  = 15 * time.Second
)

// DoubaoFetchCredits 查当前积分余额
//
// 上游只给一个整数积分（total_credit_num），没有「总量/已用」的概念，
// 因此只填 Remain；Total/Consumed 留 nil（前端显示「—」而不是编一个值）。
func (a *App) DoubaoFetchCredits(cred *DoubaoCredential) RelayCreditsResult {
	if cred == nil {
		return RelayCreditsResult{Error: "豆包凭据不可用，请先填写 Cookie"}
	}
	url := doubaoBuildQueryURL(DoubaoCreditEndpoint, cred)
	res := a.probeHTTP("POST", url, doubaoHeaders(cred), []byte(`{"need_tasks":true}`), doubaoCreditTimeout)
	if res.Err != nil {
		return RelayCreditsResult{Error: "积分接口连不上：" + res.Err.Error()}
	}
	if res.HTTP != 200 {
		return RelayCreditsResult{Error: fmt.Sprintf("积分接口 HTTP %d", res.HTTP)}
	}
	return doubaoParseCreditBody(res.Body)
}

// doubaoParseCreditBody 解析积分响应
func doubaoParseCreditBody(raw []byte) RelayCreditsResult {
	var root struct {
		Data struct {
			CreditInfo struct {
				Total float64 `json:"total_credit_num"`
				Text  string  `json:"credit_text"`
			} `json:"credit_info"`
			Tasks []map[string]any `json:"optional_tasks"`
		} `json:"data"`
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return RelayCreditsResult{Error: "积分接口返回的不是 JSON"}
	}
	if root.Code != 0 {
		return RelayCreditsResult{Error: fmt.Sprintf("积分接口返回错误 %d：%s", root.Code, doubaoBriefCodeText(root.Code))}
	}
	pending := 0
	for _, t := range root.Data.Tasks {
		if strings.Contains(strOf(t, "button_text"), "待领取") || strings.Contains(strOf(t, "button_text"), "pending") {
			pending++
		}
	}
	msg := "当前积分 " + doubaoCreditText(root.Data.CreditInfo.Total)
	if pending > 0 {
		msg += fmt.Sprintf("，%d 个任务可领取", pending)
	}
	return RelayCreditsResult{OK: true, Remain: root.Data.CreditInfo.Total, Message: msg}
}

// doubaoCreditText 积分整数转文案（上游给的是整数，但 JSON 解出来是 float64）
func doubaoCreditText(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

const (
	DoubaoQuotaEndpoint = "https://www.doubao.com/alice/commerce/sale/subscription/quota/summary/"
	// DoubaoProductLine 会员额度的产品线标识（实测只有 membership 返回额度字段，
	// 传 doubao 也能通但少了 quota_remaining_amount 与 show_consumption）
	DoubaoProductLine = "membership"
)

// DoubaoFetchQuota 查会员额度剩余
//
// 与积分是两套体系：积分在 /commerce/benefit_supply（无 /alice 前缀），
// 会员额度在 /alice/commerce。两者都叫「剩余」，但语义不同。
func (a *App) DoubaoFetchQuota(cred *DoubaoCredential) RelayCreditsResult {
	if cred == nil {
		return RelayCreditsResult{Error: "豆包凭据不可用，请先填写 Cookie"}
	}
	url := doubaoBuildQueryURL(DoubaoQuotaEndpoint, cred)
	body := []byte(`{"product_line":"` + DoubaoProductLine + `"}`)
	res := a.probeHTTP("POST", url, doubaoHeaders(cred), body, doubaoCreditTimeout)
	if res.Err != nil {
		return RelayCreditsResult{Error: "额度接口连不上：" + res.Err.Error()}
	}
	if res.HTTP != 200 {
		return RelayCreditsResult{Error: fmt.Sprintf("额度接口 HTTP %d", res.HTTP)}
	}
	return doubaoParseQuotaBody(res.Body)
}

// doubaoParseQuotaBody 解析会员额度响应
//
// 无会员时上游仍回 200，只是 hasActiveSubscription=false 且额度为 0——
// 这是「确实没有会员」，不是查询失败，所以照样返回 OK 并在文案里说清楚。
func doubaoParseQuotaBody(raw []byte) RelayCreditsResult {
	var root struct {
		Data struct {
			QuotaRemaining string `json:"quota_remaining_amount"`
			BlanceUsage    []struct {
				Title       string `json:"title"`
				TotalAmount string `json:"total_amount"`
				UsedAmount  string `json:"used_amount"`
			} `json:"quota_blance_usage"`
			MemberInfo struct {
				HasActive bool `json:"hasActiveSubscription"`
			} `json:"member_info"`
			Subscription struct {
				Display struct {
					ProductName string `json:"product_name"`
					ShortName   string `json:"short_name"`
				} `json:"display"`
			} `json:"current_subscription"`
			// IncentiveQuota 活动赠送额度（签到奖励记在这里，与套餐/赠送分开）
			IncentiveQuota struct {
				WindowLimitGroups []struct {
					FeatureGroupName string `json:"feature_group_name"`
					WindowLimits     []struct {
						TotalAmount string `json:"total_amount"`
						EndTime     int64  `json:"end_time"`
					} `json:"window_limits"`
				} `json:"window_limit_groups"`
			} `json:"incentive_quota_section"`
		} `json:"data"`
		Code int `json:"code"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return RelayCreditsResult{Error: "额度接口返回的不是 JSON"}
	}
	if root.Code != 0 {
		return RelayCreditsResult{Error: fmt.Sprintf("额度接口返回错误 %d：%s", root.Code, doubaoBriefCodeText(root.Code))}
	}
	// 上游给的是带千分位的字符串（如 "2,342"），解析前先去掉逗号
	parseAmount := func(s string) float64 {
		s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0
		}
		return f
	}
	remain := parseAmount(root.Data.QuotaRemaining)
	// 明细：套餐 / 赠送 等分类的额度构成；giftTotal 记「赠送」栏，
	// 供后面判断活动额度是否已被它包含（上游两处算的是同一笔）。
	var parts []string
	giftTotal := 0.0
	for _, u := range root.Data.BlanceUsage {
		total := parseAmount(u.TotalAmount)
		if total <= 0 {
			continue
		}
		parts = append(parts, u.Title+" "+doubaoCreditText(total))
		if u.Title == "赠送" {
			giftTotal = total
		}
	}
	// 活动赠送额度（签到奖励）。上游把它同时算进「赠送」一栏，
	// 所以只在赠送为 0（还没签到过）时才单独加一段，避免同一笔钱显示两遍。
	incentive := 0.0
	var incentiveEnd int64
	for _, g := range root.Data.IncentiveQuota.WindowLimitGroups {
		for _, w := range g.WindowLimits {
			incentive += parseAmount(w.TotalAmount)
			if w.EndTime > incentiveEnd {
				incentiveEnd = w.EndTime
			}
		}
	}

	// 额度包明细（前端账号行的数据源，一条 = 上游 quota_blance_usage 的一个分类）：
	// 套餐/赠送分开记；活动赠送若已被「赠送」栏包含就不重复列，否则补齐一条，
	// 与下方文案同一套防重复口径，避免把同一笔额度显示两遍。
	// 带宽度的明细比一个合计数字更能回答「签到攒的和豆包送的各有多少」。
	var pkgs []map[string]any
	for _, u := range root.Data.BlanceUsage {
		total := parseAmount(u.TotalAmount)
		if total <= 0 {
			continue
		}
		used := parseAmount(u.UsedAmount)
		left := total - used
		if left < 0 {
			left = 0
		}
		p := map[string]any{
			"name":     u.Title,
			"capacity": total,
			"remain":   left,
		}
		if u.Title == "赠送" && incentiveEnd > 0 {
			p["end_time"] = time.UnixMilli(incentiveEnd).Format("2006-01-02")
		}
		pkgs = append(pkgs, p)
	}
	if incentive > giftTotal {
		extra := incentive - giftTotal
		p := map[string]any{
			"name":     "活动赠送",
			"capacity": extra,
			"remain":   extra,
		}
		if incentiveEnd > 0 {
			p["end_time"] = time.UnixMilli(incentiveEnd).Format("2006-01-02")
		}
		pkgs = append(pkgs, p)
	}

	msg := "剩余额度 " + doubaoCreditText(remain)
	if len(parts) > 0 {
		msg += "（" + strings.Join(parts, " + ") + "）"
	}
	if incentive > 0 && incentive > giftTotal {
		msg += "，活动赠送 " + doubaoCreditText(incentive-giftTotal)
	}
	if incentiveEnd > 0 && incentive > 0 {
		msg += "，活动额度 " + time.UnixMilli(incentiveEnd).Format("01-02") + " 到期"
	}
	if !root.Data.MemberInfo.HasActive {
		msg += "，无生效会员"
	}
	return RelayCreditsResult{OK: true, Remain: remain, Message: msg, Packages: pkgs}
}

const (
	// DoubaoCheckinEndpoint 每日签到。scene=活动组（2026-12-13 实测：_v3 有效，_v2 也通）
	DoubaoCheckinEndpoint = "https://www.doubao.com/alice/ug/campaign/landing/checkin"
	// DoubaoCampaignV3 探索豆包领权益活动组（跟随上游默认值 um）
	DoubaoCampaignV3 = "pc_incentive_task_mvp_v3"
)

// DoubaoCheckin 每日签到（领 200 额度）：活动页只认电脑版身份且要 AgwCommonParam，
// 故签到单独构造请求；idempotent=true 表示当天已签。
func (a *App) DoubaoCheckin(cred *DoubaoCredential) RelayCheckinResult {
	if cred == nil {
		return RelayCheckinResult{State: "failed", Message: "豆包凭据不可用，请先填写 Cookie"}
	}
	url := doubaoBuildCheckinURL(cred)
	body := doubaoCheckinBody(cred)
	res := a.probeHTTP("POST", url, doubaoCheckinHeaders(cred), body, doubaoCreditTimeout)
	if res.Err != nil {
		return RelayCheckinResult{State: "failed", Message: "签到接口连不上：" + res.Err.Error()}
	}
	if res.HTTP != 200 {
		return RelayCheckinResult{State: "failed", Message: fmt.Sprintf("签到接口 HTTP %d", res.HTTP)}
	}
	return doubaoParseCheckinBody(res.Body)
}

// doubaoCheckinQuery 签到专用 query：电脑版客户端口径（活动页按它判定是否电脑版）
//
// 与聊天/菜单的网页口径分开：活动页校验「是否豆包电脑版」，缺电脑版参数会被
// 「仅支持在豆包电脑版参与」拦下。设备号仍按凭据现算，不写死。
func doubaoCheckinQuery(cred *DoubaoCredential) map[string]string {
	q := map[string]string{
		"aid":                    "1044603",
		"real_aid":               "1044603",
		"device_platform":        "web",
		"version_code":           "20800",
		"samantha_web":           "1",
		"web_platform":           "desktop",
		"doubao_device_platform": "desktop",
		"client_platform":        "pc_client",
		"pkg_type":               "release_version",
		"runtime":                "web",
		"runtime_version":        "3.42.2",
		"pc_version":             "2.33.5",
		"doubao_pc_version":      "2.33.5",
		"use-olympus-account":    "1",
		"language":               "zh",
		"region":                 "CN",
		"sys_region":             "CN",
	}
	for k, v := range doubaoDeviceParams(cred) {
		if strings.TrimSpace(v) != "" {
			q[k] = v
		}
	}
	return q
}

// doubaoBuildCheckinURL 签到地址：电脑版 query + 每次新 web_tab_id + msToken
func doubaoBuildCheckinURL(cred *DoubaoCredential) string {
	q := url.Values{}
	for k, v := range doubaoCheckinQuery(cred) {
		q.Set(k, v)
	}
	q.Set("web_tab_id", doubaoUUID())
	if cred != nil && cred.MsToken != "" {
		q.Set("msToken", cred.MsToken)
	}
	return DoubaoCheckinEndpoint + "?" + q.Encode()
}

// doubaoCheckinHeaders 签到专用请求头：电脑版 UA（带 SamanthaDoubao）+ 网页来源
//
// UA 必须带电脑版标识，否则活动页直接拒绝；其余沿用通用公开头。
func doubaoCheckinHeaders(cred *DoubaoCredential) []HeaderKV {
	ua := cred.UserAgent
	if !strings.Contains(ua, "SamanthaDoubao") {
		ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/147.0.0.0 Safari/537.36 SamanthaDoubao/2.33.5"
	}
	h := []HeaderKV{
		{"User-Agent", ua},
		{"Origin", "https://www.doubao.com"},
		{"Referer", "https://www.doubao.com/chat/"},
		{"Accept", "application/json, text/plain, */*"},
		{"Accept-Language", "zh-CN,zh;q=0.9"},
		{"Agw-Js-Conv", "str"},
		{"Content-Type", "application/json"},
		{"Cookie", cred.Cookie},
	}
	if csrf := strings.TrimSpace(doubaoCookiePairs(cred.Cookie)["passport_csrf_token"]); csrf != "" {
		h = append(h, HeaderKV{"x-tt-passport-csrf-token", csrf})
	}
	return h
}

// doubaoCheckinBody 签到请求体：scene + 按设备拼出的 AgwCommonParam（JSON 字符串）
func doubaoCheckinBody(cred *DoubaoCredential) []byte {
	dev := doubaoDeviceID(cred)
	agw := map[string]any{
		"version_code":           "0",
		"language":               "zh",
		"device_platform":        "web",
		"doubao_device_platform": "web",
		"os":                     "windows",
		"real_aid":               497858,
		"pkg_type":               "web",
		"device_id":              dev,
		"pc_version":             "2.33.5",
		"doubao_pc_version":      "2.33.5",
		"web_id":                 dev,
		"tea_uuid":               dev,
		"region":                 "cn",
		"sys_region":             "cn",
		"samantha_web":           1,
		"web_platform":           "web",
		"use-olympus-account":    1,
		"aid":                    497858,
	}
	agwJSON, _ := json.Marshal(agw)
	payload := map[string]any{
		"scene":          DoubaoCampaignV3,
		"AgwCommonParam": string(agwJSON),
	}
	b, _ := json.Marshal(payload)
	return b
}

// doubaoParseCheckinBody 解析签到响应
func doubaoParseCheckinBody(raw []byte) RelayCheckinResult {
	var root struct {
		Data struct {
			CheckedIn  bool    `json:"checked_in"`
			IDempotent bool    `json:"idempotent"`
			RewardNum  float64 `json:"reward_amount"`
		} `json:"data"`
		Code int `json:"code"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return RelayCheckinResult{State: "failed", Message: "签到接口返回的不是 JSON"}
	}
	if root.Code != 0 {
		// 710010702：活动页要求官方 SDK 现场生成的 biz_params，纯接口复现不了，
		// 且失败会消耗当天额度；标记为 unsupported（已了结）停止当天重试。
		if root.Code == 710010702 {
			return RelayCheckinResult{State: "unsupported", Message: "签到需在豆包电脑版活动页完成（上游要求活动页签名）"}
		}
		return RelayCheckinResult{State: "failed", Message: fmt.Sprintf("签到失败：%s（错误码 %d）", doubaoBriefCodeText(root.Code), root.Code)}
	}
	if root.Data.IDempotent {
		return RelayCheckinResult{State: "already", Message: "今天已签到过"}
	}
	if !root.Data.CheckedIn {
		return RelayCheckinResult{State: "failed", Message: "签到返回未成功（checked_in=false）"}
	}
	return RelayCheckinResult{State: "claimed", Message: fmt.Sprintf("签到成功，领取 %s 额度", doubaoCreditText(root.Data.RewardNum))}
}
