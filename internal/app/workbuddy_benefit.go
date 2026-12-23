// WorkBuddy 权益活动（2026-12-23）：对齐 dsh-connect-workbuddy 的福利领取。
// 两个活动：compensation（补偿）与 gift（新人礼）；路径无 /v2 前缀。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// workbuddyBenefitPaths 活动状态与领取端点（固定扇出，不猜未文档化路径）
var workbuddyBenefitPaths = map[string]struct{ status, claim string }{
	"compensation": {"/billing/meter/compensation-status", "/billing/meter/claim-compensation"},
	"gift":         {"/billing/meter/check-gift-claimed", "/billing/meter/claim-gift"},
}

// WorkBuddyBenefit 一个权益活动的状态
type WorkBuddyBenefit struct {
	Kind      string `json:"kind"`
	Active    bool   `json:"active"`
	Claimed   bool   `json:"claimed"`
	CreditNum int    `json:"credit_num"`
	EndsAtMs  int64  `json:"ends_at_ms,omitempty"`
	Claimable bool   `json:"claimable"`
	Message   string `json:"message,omitempty"`
}

// WorkBuddyBenefitsResult 两项活动的查询结果
type WorkBuddyBenefitsResult struct {
	OK       bool               `json:"ok"`
	Benefits []WorkBuddyBenefit `json:"benefits"`
	Message  string             `json:"message,omitempty"`
}

// WorkBuddyFetchBenefits 查询权益活动状态（只读）
func (a *App) WorkBuddyFetchBenefits(plainCredential string, accountKey ...string) WorkBuddyBenefitsResult {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return WorkBuddyBenefitsResult{Message: "凭据无法解析"}
	}
	out := make([]WorkBuddyBenefit, 0, len(workbuddyBenefitPaths))
	for _, kind := range []string{"compensation", "gift"} {
		p := workbuddyBenefitPaths[kind]
		b := a.workbuddyReadBenefit(c, kind, p.status, accountKey...)
		if b != nil {
			out = append(out, *b)
		}
	}
	return WorkBuddyBenefitsResult{OK: true, Benefits: out, Message: "查询完成"}
}

// workbuddyReadBenefit 读一项活动状态
func (a *App) workbuddyReadBenefit(c *WorkBuddyCred, kind, path string, accountKey ...string) *WorkBuddyBenefit {
	url := workbuddyBillingBase(c.Domain) + path
	res := a.probeHTTPForAccount(http.MethodPost, url, a.workbuddyBillingHeaders(c), []byte("{}"), 20*time.Second, firstOr(accountKey))
	if res.Err != nil {
		return nil
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil || j == nil {
		return nil
	}
	if res.HTTP < 200 || res.HTTP >= 300 || intOf(j, "code") != 0 {
		return nil
	}
	data, _ := j["data"].(map[string]any)
	if data == nil {
		data = map[string]any{}
	}
	active, _ := boolOfAny(data["active"])
	claimed, _ := boolOfAny(data["claimed"])
	b := &WorkBuddyBenefit{Kind: kind, Active: active, Claimed: claimed, CreditNum: intOf(data, "credit_num")}
	b.EndsAtMs = workbuddyBenefitTime(strOf(data, "end_time"))
	b.Claimable = b.Active && !b.Claimed
	return b
}

// WorkBuddyClaimBenefit 领取一项活动（会改变账号状态，只有用户显式点击才调用）
func (a *App) WorkBuddyClaimBenefit(plainCredential, kind string, accountKey ...string) (string, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return "", "凭据无法解析"
	}
	if c.EnterpriseID != "" {
		return "unsupported", "企业账号不支持权益领取"
	}
	p, ok := workbuddyBenefitPaths[kind]
	if !ok {
		return "", "未知的权益类型"
	}
	if before := a.workbuddyReadBenefit(c, kind, p.status, accountKey...); before == nil {
		return "", "读取权益状态失败"
	} else if before.Claimed {
		return "already", "该权益已领取"
	} else if !before.Active {
		return "inactive", "该权益活动未生效"
	}
	url := workbuddyBillingBase(c.Domain) + p.claim
	res := a.probeHTTPForAccount(http.MethodPost, url, a.workbuddyBillingHeaders(c), []byte("{}"), 20*time.Second, firstOr(accountKey))
	if res.Err != nil {
		return "", "请求失败：" + res.Err.Error()
	}
	var j map[string]any
	json.Unmarshal(res.Body, &j)
	if res.HTTP >= 200 && res.HTTP < 300 && intOf(j, "code") == 0 {
		return "claimed", "领取成功"
	}
	msg := strOf(j, "msg")
	if msg == "" {
		msg = "HTTP " + Itoa(res.HTTP)
	}
	if strings.Contains(msg, "已") || strings.Contains(strings.ToLower(msg), "already") {
		return "already", "该权益已领取"
	}
	return "", "领取失败：" + msg
}

// workbuddyBenefitTime 解析上游本地时间串（YYYY-MM-DD HH:MM:SS）
func workbuddyBenefitTime(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}
