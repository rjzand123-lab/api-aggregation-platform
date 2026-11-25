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
