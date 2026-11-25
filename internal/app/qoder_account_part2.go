// 本文件由 qoder_account.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
)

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
	Supported    bool
	ShowCampaign bool
	Claimable    bool
	ClaimedToday bool
	Campaign     *QoderCampaign
	Reason       string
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
