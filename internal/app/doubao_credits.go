// 豆包：积分查询（/commerce/benefit_supply/credit 这一组，注意没有 /alice 前缀）。
//
// 实测 2026-12-13：POST + {"need_tasks":true} 即返回 total_credit_num 与可选任务；
// 会员额度走另一组 /alice/commerce/...，本文件只做积分。
package app

import (
	"encoding/json"
	"fmt"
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
			MemberInfo     struct {
				HasActive bool `json:"hasActiveSubscription"`
			} `json:"member_info"`
			Subscription struct {
				Display struct {
					ProductName string `json:"product_name"`
					ShortName   string `json:"short_name"`
				} `json:"display"`
			} `json:"current_subscription"`
		} `json:"data"`
		Code int `json:"code"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return RelayCreditsResult{Error: "额度接口返回的不是 JSON"}
	}
	if root.Code != 0 {
		return RelayCreditsResult{Error: fmt.Sprintf("额度接口返回错误 %d：%s", root.Code, doubaoBriefCodeText(root.Code))}
	}
	var remain float64
	if s := strings.TrimSpace(root.Data.QuotaRemaining); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			remain = f
		}
	}
	if !root.Data.MemberInfo.HasActive {
		return RelayCreditsResult{OK: true, Remain: remain, Message: "该账号没有生效中的会员，额度为 0"}
	}
	name := root.Data.Subscription.Display.ShortName
	if name == "" {
		name = root.Data.Subscription.Display.ProductName
	}
	return RelayCreditsResult{OK: true, Remain: remain,
		Message: "会员额度剩余 " + strconv.FormatFloat(remain, 'f', -1, 64) + "（" + name + "）"}
}
