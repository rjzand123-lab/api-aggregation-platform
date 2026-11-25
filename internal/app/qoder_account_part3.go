// 本文件由 qoder_account.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strconv"
	"strings"
)

// classifyQoderCampaign 把活动接口的响应文档归类成签到状态
//
// 抽成纯函数是为了可测：这段判定的三种错法（把「用错 ClientType 的空文档」
// 当成没活动、把「已领」当成没活动、把非领奖励活动当成签到）都会静默失败，
// 只有对着构造的文档逐条断言才拦得住。
func classifyQoderCampaign(doc map[string]any) QoderCampaignState {
	st := QoderCampaignState{
		Supported:    true,
		ShowCampaign: doc["showCampaign"] == true,
		Claimable:    doc["claimable"] == true,
	}
	list, _ := doc["campaigns"].([]any)
	for _, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		action := strOf(m, "actionType")
		status := strOf(m, "claimStatus")
		id := strOf(m, "campaignId")
		if action != "CLAIM_BENEFIT" {
			continue
		}
		if status == "CLAIMED" {
			st.ClaimedToday = true
		}
		if status == "CLAIMABLE" && id != "" {
			cp := QoderCampaign{ID: id, Action: action, Status: status}
			if benefit, ok := m["benefit"].(map[string]any); ok {
				if strOf(benefit, "kind") == "CREDITS" {
					cp.Reward = qoderNumPtr(benefit["amount"])
				}
			}
			st.Campaign = &cp
		}
	}
	if st.Campaign != nil {
		st.Claimable = true
		st.Reason = "今日有可领取的奖励"
		if st.Campaign.Reward != nil {
			st.Reason += "（+" + qoderNumText(*st.Campaign.Reward) + " credits）"
		}
	} else if st.ClaimedToday {
		st.Reason = "今日奖励已领取过"
	} else {
		st.Reason = "当前账号没有进行中的签到活动"
	}
	return st
}

// QoderClaimCampaign 领取今日签到奖励
//
// 返回的 State 与 relay_account_checkin 的契约一致：
//
//	claimed   —— 本次真的领到了
//	already   —— 今天已领 / 活动已下线（幂等，不算失败）
//	unsupported —— 该账号没有签到活动
//	failed    —— 网络或其它错误
func (a *App) QoderClaimCampaign(plain string, keyID int) RelayCheckinResult {
	c := a.QoderResolveCredential(plain, keyID)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return RelayCheckinResult{State: "failed", Message: "Qoder 凭据无法解析（缺少 token）"}
	}
	st, errMsg := a.QoderFetchCampaign(c)
	if errMsg != "" {
		return RelayCheckinResult{State: "failed", Message: errMsg}
	}
	if !st.Supported {
		return RelayCheckinResult{State: "unsupported", Message: st.Reason}
	}
	if st.Campaign == nil {
		// 有活动但今天没得领 → already；连活动开关都没有 → unsupported。
		// 这两支必须分开：把「没有活动」报成 already 会让界面显示「已签到」
		// 却看不到积分变化（插件侧就是这么踩过的）。
		if st.ShowCampaign || st.ClaimedToday {
			return RelayCheckinResult{State: "already", Message: st.Reason}
		}
		return RelayCheckinResult{State: "unsupported", Message: st.Reason}
	}

	path := QoderPathCampaigns + "/" + urlPathEscape(st.Campaign.ID) + "/claim"
	res := a.probeHTTP("POST", QoderOpenAPI+path, append(qoderAccountHeaders(c.Token),
		HeaderKV{"Content-Type", "application/json"}), []byte("{}"), qoderAccountTimeout)
	if res.Err != nil {
		return RelayCheckinResult{State: "failed", Message: "领取请求连不上：" + res.Err.Error()}
	}
	if res.HTTP == 404 || res.HTTP == 410 {
		return RelayCheckinResult{State: "already", Message: "领取窗口已结束或活动已下线"}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		text := strings.ToLower(string(res.Body))
		// 上游明说「已领过 / 不符合条件」时按已领处理（幂等重试的常见返回）
		for _, needle := range []string{"已领取", "已经领取", "重复领取", "already", "not eligible"} {
			if strings.Contains(text, needle) {
				return RelayCheckinResult{State: "already", Message: "今日奖励已领取过"}
			}
		}
		brief := truncateString(strings.Join(strings.Fields(string(res.Body)), " "), 120)
		return RelayCheckinResult{State: "failed", Message: "领取失败（HTTP " + strconv.Itoa(res.HTTP) + "）" + brief}
	}
	msg := "已领取今日奖励"
	if st.Campaign.Reward != nil {
		msg = "已领取 +" + qoderNumText(*st.Campaign.Reward) + " credits"
	}
	return RelayCheckinResult{State: "claimed", Message: msg}
}

// urlPathEscape 路径段转义（campaignId 来自上游，仍按不可信处理）
func urlPathEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.' || r == '~':
			b.WriteRune(r)
		default:
			b.WriteString("%")
			const hexd = "0123456789ABCDEF"
			b.WriteByte(hexd[(r>>4)&0xF])
			b.WriteByte(hexd[r&0xF])
		}
	}
	return b.String()
}
