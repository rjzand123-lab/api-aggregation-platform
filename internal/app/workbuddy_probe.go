// WorkBuddy 渠道探活：模型目录、积分、签到。
//
// 纯 Go 实现，无 PHP 依赖（common/ 下的 PHP 是不执行的历史死代码）。
package app

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// workbuddyBillingBase 计费/积分接口基址
//
// 注意：**与 chat 基址不同**。国区 chat 走 copilot.tencent.com，但积分/签到走
// www.codebuddy.cn —— 把 chat 的域名套到计费上会让查积分/签到打到错误的域。
func workbuddyBillingBase(domain string) string {
	if WorkBuddyRegion(domain) == "global" {
		return "https://www.workbuddy.ai"
	}
	return "https://www.codebuddy.cn"
}

// workbuddyBillingHeaders 计费接口请求头（含客户端身份块）
//
// 与 chat 的差别：**不带** X-Agent-Intent / X-Agent-Purpose —— 它们描述一次对话，
// 而查积分/签到不是对话。其余身份块（UA / 归属头 / 设备对 / X-No-* 约定）保持一致，
// 否则同一账号在对话与计费两条链路上会表现为两台不同机器。
func (a *App) workbuddyBillingHeaders(c *WorkBuddyCred) []HeaderKV {
	origin := WorkBuddyOrigin(c.Domain)
	headers := []HeaderKV{
		{"Accept", "application/json"},
		{"Accept-Language", workbuddyAcceptLanguage(c.Domain)},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyClientUA},
		{"Authorization", "Bearer " + c.AccessToken},
	}
	headers = append(headers, workbuddyAttributionHeaders(workbuddyClientVersion)...)
	headers = append(headers, HeaderKV{"x-codebuddy-request", "1"})

	// 设备身份：与 chat 路必须是同一份（chat 与 billing 共用，见 relay-device）
	if machine, session := a.relayDeviceWorkBuddy(c.UID); machine != "" && session != "" {
		headers = append(headers,
			HeaderKV{"X-Machine-ID", machine},
			HeaderKV{"X-Session-ID", session})
	}
	if tok := relayDeviceToken(); tok != "" {
		headers = append(headers, HeaderKV{"X-Device-Token", tok})
	}

	if c.UID != "" {
		headers = append(headers, HeaderKV{"X-User-Id", c.UID})
	} else {
		headers = append(headers, HeaderKV{"X-No-User-Id", "1"})
	}
	if c.EnterpriseID != "" {
		// 企业号：两个 ID 头成对发，缺一个对不上企业口径
		headers = append(headers,
			HeaderKV{"X-Enterprise-Id", c.EnterpriseID},
			HeaderKV{"X-Tenant-Id", c.EnterpriseID})
	}
	if c.Domain != "" {
		headers = append(headers, HeaderKV{"X-Domain", c.Domain})
	}
	return headers
}

// WorkBuddyModelProbe 模型目录探测结果
type WorkBuddyModelProbe struct {
	Models []string
	URL    string
	Error  string
}

// WorkBuddyModelItem 目录里的一条模型（形状对齐前端 mergeFromApi 的入参）
//
// 为什么不能只回 []string：前端 source-modal-models.js 的 mergeFromApi 读的是
// m.id / m.name / m.multiplier / m.vision。只回字符串数组时 m.id 恒为
// undefined，模型虽被 push 进列表但每行都是空的一片——用户划到底也"看不到
// 模型"。这里直接给出结构化字段，前后端契约对齐。
type WorkBuddyModelItem struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Multiplier *float64 `json:"multiplier,omitempty"`
	Vision     bool     `json:"vision,omitempty"`
	// 以下能力字段上游 /v3/config 本来就返回，此前全部丢弃
	// （2026-11-24：实测 contextWindow.defaultLength=300000、
	//  maxInputTokens=960000、maxOutputTokens=64000、supportsToolCall 等）。
	// 拿到就能自动填 model_meta，不必管理员手工录。
	ContextWindow   int  `json:"context_window,omitempty"`    // 默认窗口（contextWindow.defaultLength）
	MaxInputTokens  int  `json:"max_input_tokens,omitempty"`  // 上限输入
	MaxOutputTokens int  `json:"max_output_tokens,omitempty"` // 最大输出
	Tools           bool `json:"tools,omitempty"`             // supportsToolCall
	Reasoning       bool `json:"reasoning,omitempty"`         // supportsReasoning
}

// WorkBuddyProbeModels 从 /v3/config 拉模型目录
//
// 注意：旧的 /console/enterprises/personal/models 在国际版 500，国区也非权威；
// /v3/config 才是产品文档与桌面客户端一致的路径。
//
// 返回 (结构化模型, 请求地址, 错误)。第二个返回值仍是 []string 兼容旧调用方，
// 见 WorkBuddyProbeModelsRich。
func (a *App) WorkBuddyProbeModels(plainCredential string) ([]string, string, string) {
	rich, url, errMsg := a.WorkBuddyProbeModelsRich(plainCredential)
	if errMsg != "" {
		return nil, url, errMsg
	}
	ids := make([]string, 0, len(rich))
	for _, m := range rich {
		ids = append(ids, m.ID)
	}
	return ids, url, ""
}

// WorkBuddyProbeModelsRich 拉目录并保留倍率/显示名/视觉能力
func (a *App) WorkBuddyProbeModelsRich(plainCredential string) ([]WorkBuddyModelItem, string, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return nil, "", "凭据无法解析：需要 accessToken（或完整 JSON）"
	}
	base := WorkBuddyChatBase(c.Domain)
	url := base + "/v3/config"
	headers := a.workbuddyBillingHeaders(c)
	res := a.probeHTTP(http.MethodGet, url, headers, nil, 20*time.Second)
	if res.Err != nil {
		return nil, url, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, url, "上游 HTTP " + itoa(res.HTTP)
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil, url, "响应不是 JSON"
	}
	items := extractModelItems(j)
	if len(items) == 0 {
		return nil, url, "响应中没有模型列表"
	}
	return items, url, ""
}

// workbuddyParseCredits 把上游的 "x0.15" 解析成 0.15
//
// 上游倍率有两种写法（"x0.15" 与裸 "0.15"），单位词不一定会出现；
// 解析不出来就返回 nil（前端据此不显示倍率标签，而不是显示 ×NaN）。
func workbuddyParseCredits(s string) *float64 {
	t := strings.TrimSpace(strings.ToLower(s))
	if t == "" {
		return nil
	}
	t = strings.TrimPrefix(t, "x")
	t = strings.TrimSuffix(t, "credits")
	t = strings.TrimSpace(t)
	if t == "" {
		return nil
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return nil
	}
	return &v
}

// mapOfAny 把任意值收敛成 map；不是对象时返回 nil（避免各处重复断言）
func mapOfAny(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}
