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

// extractModelItems 从 /v3/config 里提取结构化模型列表（去重保序）
//
// 优先读顶层 data.models（实测最权威、带 credits）；找不到时退回递归扫描，
// 兼容不同版本把目录放在别处的情况。
func extractModelItems(root map[string]any) []WorkBuddyModelItem {
	out := make([]WorkBuddyModelItem, 0, 32)
	seen := map[string]bool{}

	add := func(m map[string]any) {
		id := strings.TrimSpace(strOf(m, "id"))
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, WorkBuddyModelItem{
			ID:         id,
			Name:       strings.TrimSpace(strOf(m, "name")),
			Multiplier: workbuddyParseCredits(strOf(m, "credits")),
			Vision:     boolOf(m, "supportsImages"),
			// 长度信息：优先 contextWindow.defaultLength，退回 maxInputTokens。
			// 用 defaultLength 而不是上限 960000——默认值是产品实际用的窗口，
			// 上限是理论可配的最大值，按上限填会让预算算得过于乐观。
			ContextWindow:   workbuddyContextLen(m),
			MaxInputTokens:  intOf(m, "maxInputTokens"),
			MaxOutputTokens: intOf(m, "maxOutputTokens"),
			Tools:           boolOf(m, "supportsToolCall"),
			Reasoning:       boolOf(m, "supportsReasoning"),
		})
	}

	// 首选：data.models（或根上的 models）
	for _, holder := range []map[string]any{root, mapOfAny(root["data"])} {
		if holder == nil {
			continue
		}
		if arr, ok := holder["models"].([]any); ok {
			for _, it := range arr {
				if m, ok := it.(map[string]any); ok {
					add(m)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	// 兜底：递归扫描（只收带 id 的对象）
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 6 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok && strings.TrimSpace(strOf(m, "id")) != "" {
					add(m)
					continue
				}
				walk(item, depth+1)
			}
		case map[string]any:
			for _, val := range x {
				walk(val, depth+1)
			}
		}
	}
	walk(root, 0)
	return out
}

// WorkBuddyCreditsResult 积分查询结果
type WorkBuddyCreditsResult struct {
	OK       bool
	Total    float64
	Accounts []map[string]any
	Message  string
	Error    string
}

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
		return WorkBuddyCreditsResult{Error: "上游 HTTP " + itoa(res.HTTP)}
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return WorkBuddyCreditsResult{Error: "响应不是 JSON"}
	}
	if code := intOf(j, "code"); code != 0 {
		msg := strOf(j, "msg")
		if msg == "" {
			msg = "HTTP " + itoa(res.HTTP)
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
		msg = "HTTP " + itoa(res.HTTP)
	}
	return WorkBuddyCheckinResult{Message: "签到失败：" + msg}
}

// ---------------------------------------------------------------- 工具

// extractModelIDs 从响应里提取模型 ID 列表（兼容多种嵌套）
func extractModelIDs(root map[string]any) []string {
	var out []string
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 6 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					if id := modelIDOf(m); id != "" {
						out = append(out, id)
						continue
					}
				}
				walk(item, depth+1)
			}
		case map[string]any:
			if id := modelIDOf(x); id != "" && depth > 0 {
				out = append(out, id)
				return
			}
			for _, val := range x {
				walk(val, depth+1)
			}
		}
	}
	walk(root, 0)
	// 去重保序
	seen := map[string]bool{}
	uniq := make([]string, 0, len(out))
	for _, id := range out {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	return uniq
}

// modelIDOf 从模型对象里取 ID
func modelIDOf(m map[string]any) string {
	for _, k := range []string{"modelId", "model_id", "id", "model", "name"} {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// trimNumStr 浮点转字符串（去掉多余小数位）
func trimNumStr(f float64) string {
	if f == float64(int(f)) {
		return itoa(int(f))
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// workbuddyContextLen 从模型对象取「默认上下文窗口」
//
// 上游形状：contextWindow: {defaultLength: 300000, supportedLengths: [...]}
// 优先 defaultLength（产品实际用的窗口）；缺失时退回 maxInputTokens（理论上限）。
// 两者都没有则返回 0（= 未知，调用方跳过写入）。
func workbuddyContextLen(m map[string]any) int {
	if cw := mapOfAny(m["contextWindow"]); cw != nil {
		if n := intOf(cw, "defaultLength"); n > 0 {
			return n
		}
	}
	return intOf(m, "maxInputTokens")
}
