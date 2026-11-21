// Qoder 账号侧平面：额度查询 + 每日签到活动（protocol=qoder 专用）。
//
// 与 qoder.go 的 OpenAPI 平面（PAT 交换 / 刷新 / userinfo）**同一个 host**，
// 但用的是另一套客户端契约，两个易错点都在这里：
//
//  1. `Cosy-ClientType` 必须是 **10**（App 主包的全局常量），不是网关平面的 5。
//     `GET /sash/api/v1/me/campaigns` **按客户端类型门控**：用 5 会稳定返回
//     `{showCampaign:false,claimable:false,campaigns:[]}`——这个形状与「账号
//     压根没有活动」完全一样，据此判断会把有奖励的账号误判成「无活动」。
//
//  2. 额度有两条来源，优先 App 自己那条，失败才回落 COSY 签名那条：
//     - `GET /sash/api/v2/me/usage`（普通 Bearer，字段更全）
//     - `GET /api/v2/quota/usage`（COSY 签名，社区参考实现那条）
//
// 签到是**真领取**：`POST /sash/api/v1/me/campaigns/<campaignId>/claim`，
// 路径由活动页自己的 JS 拼成（静态搜 /sash/ 搜不到，早期据此误判为「无领取接口」）。
//
// 契约来源：DSH 插件 dsh-workbuddy-trae-qoder-connect 的
// lib/providers/qoder/index.js（createQoderAccountClient），并与本机实测对照。
//
// 安全：token/PAT 只在内存里流转，不写日志、不进返回体。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

const (
	// QoderOpenAPIAccountClientType OpenAPI「账号侧」客户端类型（App 主包常量 10）
	//
	// 注意与 QoderOpenAPIClientType(=5) 区分：5 是 PAT 交换/刷新那条线，
	// 10 是 App 自己打额度与签到活动那条线。混用会让签到活动静默变空。
	QoderOpenAPIAccountClientType = "10"
	// QoderPathAccountUsage App 自己的额度接口（OpenAPI 平面，普通 Bearer）
	QoderPathAccountUsage = "/sash/api/v2/me/usage"
	// QoderPathCampaigns 签到活动列表（OpenAPI 平面，按 ClientType 门控）
	QoderPathCampaigns = "/sash/api/v1/me/campaigns"
	// QoderPathQuotaLegacy 备用额度接口（COSY 签名平面）
	QoderPathQuotaLegacy = "/api/v2/quota/usage"
	// qoderAccountTimeout 账号侧请求超时
	qoderAccountTimeout = 20 * time.Second
)

// qoderAccountHeaders 账号侧请求头（普通 Bearer + ClientType 10）
func qoderAccountHeaders(token string) []HeaderKV {
	return []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + token},
		{"Cosy-ClientType", QoderOpenAPIAccountClientType},
		{"User-Agent", "Qoder"},
	}
}

// qoderAccountGET 打一次账号侧 GET，返回 (httpCode, body, err)
func (a *App) qoderAccountGET(path, token string) (int, string, error) {
	res := a.probeHTTP("GET", QoderOpenAPI+path, qoderAccountHeaders(token), nil, qoderAccountTimeout)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// qoderCreditsShape 额度归一结果
//
// 与插件 shapeQuota 同口径：percentage 统一成 0..1；total==0 视为不限量。
type qoderCreditsShape struct {
	Source     string
	Used       *float64
	Total      *float64
	Remaining  *float64
	Percentage *float64
	Unlimited  bool
	Message    string
}

// qoderNumPtr 宽松取数字指针（数字串也认）；取不到返回 nil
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

// qoderShapeAccountUsage 解析 /sash/api/v2/me/usage
//
// 实测要点（来自插件注释，且本机对照一致）：
//   - `displayMode == "enterprise"` 时没有可用数字，只有外链；
//   - `userQuota` 可能是 0/0 而真正可用的是 `addOnQuota`（加油包），
//     只读 userQuota 会得到 0/0 并被 `total==0` 误判成「不限量」，所以必须合并。
func qoderShapeAccountUsage(doc map[string]any) (qoderCreditsShape, bool) {
	if strOf(doc, "displayMode") == "enterprise" {
		return qoderCreditsShape{Source: "account-usage", Unlimited: false,
			Message: "企业账号额度需在 Qoder 控制台查看"}, false
	}
	usage, ok := doc["qoderUsage"].(map[string]any)
	if !ok || usage == nil {
		return qoderCreditsShape{}, false
	}
	user, _ := usage["userQuota"].(map[string]any)
	addOn, _ := usage["addOnQuota"].(map[string]any)
	if user == nil {
		user = map[string]any{}
	}
	if addOn == nil {
		addOn = map[string]any{}
	}
	used := qoderSumPtr(qoderNumPtr(user["used"]), qoderNumPtr(addOn["used"]))
	total := qoderSumPtr(qoderNumPtr(user["total"]), qoderNumPtr(addOn["total"]))
	out := qoderCreditsShape{Source: "account-usage", Used: used, Total: total}
	// 合并后按 used/total 重算占比，避免「主额度占比」与合并账不一致
	if total != nil && used != nil && *total > 0 {
		p := *used / *total
		out.Percentage = &p
	}
	out.Remaining = qoderDeriveRemaining(total, used, nil)
	out.Unlimited = total != nil && *total == 0
	return out, true
}

// qoderDeriveRemaining 剩余额度：优先上游给的 remaining，缺失时用 total-used
func qoderDeriveRemaining(total, used, remaining *float64) *float64 {
	if remaining != nil {
		return remaining
	}
	if total != nil && used != nil {
		r := *total - *used
		if r < 0 {
			r = 0
		}
		return &r
	}
	return nil
}

// qoderShapeLegacyQuota 解析 /api/v2/quota/usage（COSY 平面）
func qoderShapeLegacyQuota(doc map[string]any) (qoderCreditsShape, bool) {
	user, ok := doc["userQuota"].(map[string]any)
	if !ok || user == nil {
		return qoderCreditsShape{}, false
	}
	used := qoderNumPtr(user["used"])
	total := qoderNumPtr(user["total"])
	remaining := qoderNumPtr(user["remaining"])
	if used == nil && total == nil && remaining == nil {
		return qoderCreditsShape{}, false
	}
	out := qoderCreditsShape{Source: "quota-usage", Used: used, Total: total}
	out.Remaining = qoderDeriveRemaining(total, used, remaining)
	// 有的实现给 0..1 比例，有的给 0..100 百分数 —— 统一成 0..1
	if p := qoderNumPtr(user["percentage"]); p != nil {
		v := *p
		if v > 1 {
			v /= 100
		}
		out.Percentage = &v
	} else if total != nil && used != nil && *total > 0 {
		v := *used / *total
		out.Percentage = &v
	}
	out.Unlimited = total != nil && *total == 0
	return out, true
}

// QoderFetchCredits 查询账号额度（对齐 PHP/PHP 侧 relay_account_credits 的口径）
//
// 先打 App 那条（Bearer + ClientType 10），失败回落 COSY 签名那条；
// 两条都失败才返回错误。凭据解析失败或上游拒绝时给出可读原因，不假装成功。
func (a *App) QoderFetchCredits(plain string, keyID int) RelayCreditsResult {
	c := a.QoderResolveCredential(plain, keyID)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return RelayCreditsResult{Error: "Qoder 凭据无法解析（缺少 token），请重新用 PAT 登录"}
	}
	var errs []string

	httpCode, body, err := a.qoderAccountGET(QoderPathAccountUsage, c.Token)
	if err != nil {
		errs = append(errs, "额度接口连不上："+err.Error())
	} else if httpCode >= 200 && httpCode < 300 {
		var doc map[string]any
		if json.Unmarshal([]byte(body), &doc) == nil && doc != nil {
			if shape, ok := qoderShapeAccountUsage(doc); ok {
				return qoderCreditsToResult(shape)
			}
			if doc["displayMode"] != nil {
				// 企业账号：上游没给可用数字，按「不限量」之外的中性结果返回
				return RelayCreditsResult{OK: true, Error: "",
					Message: "企业账号额度需在 Qoder 控制台查看"}
			}
			errs = append(errs, "额度接口没有返回 qoderUsage")
		} else {
			errs = append(errs, "额度接口返回的不是 JSON")
		}
	} else {
		errs = append(errs, "额度接口 HTTP "+strconv.Itoa(httpCode))
	}

	// 回落：COSY 签名的备用额度接口
	if strings.TrimSpace(c.UID) != "" {
		rawURL := QoderOpenAPI + QoderPathQuotaLegacy
		headers, herr := QoderCosyHeaders(nil, rawURL, c)
		if herr == nil {
			res := a.probeHTTP("GET", rawURL, append(headers,
				HeaderKV{"Accept", "application/json"},
				HeaderKV{"User-Agent", "qoder-connect"}), nil, qoderAccountTimeout)
			if res.Err != nil {
				errs = append(errs, "备用额度接口连不上："+res.Err.Error())
			} else if res.HTTP >= 200 && res.HTTP < 300 {
				var doc map[string]any
				if json.Unmarshal(res.Body, &doc) == nil && doc != nil {
					if shape, ok := qoderShapeLegacyQuota(doc); ok {
						return qoderCreditsToResult(shape)
					}
					errs = append(errs, "备用额度接口没有返回 userQuota")
				} else {
					errs = append(errs, "备用额度接口返回的不是 JSON")
				}
			} else {
				errs = append(errs, "备用额度接口 HTTP "+strconv.Itoa(res.HTTP))
			}
		}
	}
	if len(errs) == 0 {
		errs = append(errs, "额度查询失败")
	}
	return RelayCreditsResult{Error: strings.Join(errs, " ／ ")}
}

// qoderCreditsToResult 额度归一结果 → 统一返回结构
func qoderCreditsToResult(s qoderCreditsShape) RelayCreditsResult {
	remain := float64(0)
	if s.Remaining != nil {
		remain = *s.Remaining
	}
	msg := "剩余 " + qoderNumText(remain)
	if s.Unlimited {
		msg = "不限量（上游未给总额）"
	} else if s.Used != nil {
		msg += " · 已用 " + qoderNumText(*s.Used)
	}
	return RelayCreditsResult{
		OK:       true,
		Remain:   remain,
		Total:    s.Total,
		Consumed: s.Used,
		Ratio:    s.Percentage,
		Message:  msg,
	}
}

// trimFloat 去掉浮点尾随零（给用户看的数字）
func qoderNumText(f float64) string {
	s := strconv.FormatFloat(f, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}

// QoderCampaign 一条签到活动（只留判定与展示需要的字段）
type QoderCampaign struct {
	ID        string
	Action    string
	Status    string
	Reward    *float64
	Available bool
}

// QoderCampaignState 签到活动整体状态
type QoderCampaignState struct {
	// Supported false = 该账号没有签到活动（上游 404 或空文档）
	Supported   bool
	ShowCampaign bool
	Claimable   bool
	ClaimedToday bool
	Campaign    *QoderCampaign
	Reason      string
}

// QoderFetchCampaign 读取签到活动状态（只读）
//
// 判定优先看 campaigns[] 的逐条 claimStatus（权威），其次才退回
// showCampaign/claimable 汇总字段——汇总是服务端算的，可能与逐条不一致。
func (a *App) QoderFetchCampaign(c *QoderCredential) (QoderCampaignState, string) {
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return QoderCampaignState{}, "Qoder 凭据无法解析（缺少 token）"
	}
	httpCode, body, err := a.qoderAccountGET(QoderPathCampaigns, c.Token)
	if err != nil {
		return QoderCampaignState{}, "签到活动接口连不上：" + err.Error()
	}
	if httpCode == 404 {
		return QoderCampaignState{Supported: false, Reason: "当前账号没有签到活动"}, ""
	}
	if httpCode < 200 || httpCode >= 300 {
		return QoderCampaignState{}, "签到活动接口 HTTP " + strconv.Itoa(httpCode)
	}
	var doc map[string]any
	if json.Unmarshal([]byte(body), &doc) != nil || doc == nil {
		return QoderCampaignState{}, "签到活动接口返回的不是 JSON"
	}
	return classifyQoderCampaign(doc), ""
}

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
