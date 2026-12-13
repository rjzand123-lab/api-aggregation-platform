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
