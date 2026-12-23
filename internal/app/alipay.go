// 支付宝 MaaS（protocol=alipay）：API Key 认证，OpenAI 兼容转发 + 模型厂商路由。
package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	// AlipayDefaultChatURL 支付宝 MaaS 对话端点（OpenAI 兼容）
	AlipayDefaultChatURL = "https://maas-api.antdigital.com/v1/chat/completions"
	// AlipayPublicCatalogURL 支付宝 MaaS 公开模型目录（无需登录）
	AlipayPublicCatalogURL = "https://maas.antdigital.com/api/v1/model-service/public/page-list"
	// AlipayPublicProviderURL 支付宝 MaaS 公开厂商列表（无需登录）
	AlipayPublicProviderURL = "https://maas.antdigital.com/api/v1/model-service/public/provider-list"
)

// AlipayCredential 支付宝凭据（裸 API Key 或 {"apiKey":"..."} JSON）
type AlipayCredential struct {
	APIKey string
}

// alipayKeyOK 拦截空串/超长/空白，防止请求头注入。
func alipayKeyOK(key string) bool {
	if len(key) < 8 || len(key) > 4096 {
		return false
	}
	for i := 0; i < len(key); i++ {
		switch key[i] {
		case ' ', '\t', '\r', '\n', '\v', '\f':
			return false
		}
	}
	return true
}

// AlipayParseCredential 解析支付宝凭据：裸 Key 直接收，JSON 取 apiKey。
func AlipayParseCredential(plain string) *AlipayCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 8192 {
		return nil
	}
	if plain[0] != '{' {
		if !alipayKeyOK(plain) {
			return nil
		}
		return &AlipayCredential{APIKey: plain}
	}
	var j map[string]any
	if json.Unmarshal([]byte(plain), &j) != nil {
		return nil
	}
	key := strings.TrimSpace(firstNonEmptyStr(j, "apiKey", "api_key", "key"))
	if !alipayKeyOK(key) {
		return nil
	}
	return &AlipayCredential{APIKey: key}
}

// AlipayCredentialError 凭据缺失/格式错误时的中文提示。
func AlipayCredentialError(plain string) string {
	if AlipayParseCredential(plain) == nil {
		return "支付宝 API Key 格式不正确：请填写控制台签发的 Key，或粘贴 {\"apiKey\":\"...\"} JSON"
	}
	return ""
}

// alipayEndpoint 推理地址：后台配置的 base_url 优先，否则用官方默认地址。
func alipayEndpoint(src map[string]any) string {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base != "" {
		return base
	}
	return AlipayDefaultChatURL
}

// alipayUpstreamHeaders 支付宝上游请求头。
func alipayUpstreamHeaders(apiKey string, stream bool) []HeaderKV {
	accept := "application/json"
	if stream {
		accept = "text/event-stream"
	}
	return []HeaderKV{
		{"Authorization", "Bearer " + apiKey},
		{"Content-Type", "application/json"},
		{"Accept", accept},
	}
}

// alipayNormalizeProvider 校验客户端传来的 provider 路由字段。
// 只接受 {"only":[...]} / {"order":[...]}（厂商名如 antdigital/deepseek）。
func alipayNormalizeProvider(body map[string]any) string {
	raw, ok := body["provider"]
	if !ok || raw == nil {
		return ""
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return "provider 必须是对象：{\"only\":[\"antdigital\"]} 或 {\"order\":[\"deepseek\",\"antdigital\"]}"
	}
	if msg := alipayProviderListField(m, "only"); msg != "" {
		return msg
	}
	if msg := alipayProviderListField(m, "order"); msg != "" {
		return msg
	}
	for k := range m {
		if k != "only" && k != "order" {
			return "provider 只支持 only/order 两个字段"
		}
	}
	return ""
}

// alipayProviderListField 校验 provider 的 only / order 列表。
func alipayProviderListField(m map[string]any, field string) string {
	v, ok := m[field]
	if !ok || v == nil {
		return ""
	}
	arr, ok := v.([]any)
	if !ok {
		return "provider." + field + " 必须是厂商名数组"
	}
	if len(arr) == 0 {
		return "provider." + field + " 不能为空数组"
	}
	for _, it := range arr {
		s, ok := it.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "provider." + field + " 的每一元素都必须是非空字符串"
		}
		s = strings.TrimSpace(s)
		if !alipayProviderNameOK(s) {
			return "provider." + field + " 里的厂商名 \"" + s + "\" 不合法（示例：antdigital、deepseek）"
		}
	}
	return ""
}

// alipayProviderNameOK 厂商名只允许 ASCII 字母数字和 - _。
func alipayProviderNameOK(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// alipayAnyStrings 把 []string 转成 []any（校验与 JSON 下发都按 []any 处理）。
func alipayAnyStrings(list []string) []any {
	out := make([]any, 0, len(list))
	for _, s := range list {
		out = append(out, s)
	}
	return out
}

// AlipayBuildRequest 构造支付宝上游请求（OpenAI 兼容 + 厂商字段校验）。
func (a *App) AlipayBuildRequest(src map[string]any, cred *AlipayCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if cred == nil || cred.APIKey == "" {
		return nil, fmt.Errorf("支付宝渠道凭据不可用：请填写 API Key")
	}
	if msg := alipayNormalizeProvider(body); msg != "" {
		return nil, fmt.Errorf("参数错误：%s", msg)
	}
	payload := copyMap(body)
	if _, has := payload["provider"]; !has {
		model := strings.TrimSpace(strOf(payload, "model"))
		if order := AlipayProviderOrderForModel(src, model); len(order) > 0 {
			// 配置里的厂商顺序是 []string，而客户端 JSON 解出来是 []any；
			// 校验按 []any 断言，这里先转成 []any 再校验并下发。
			pm := map[string]any{"order": alipayAnyStrings(order)}
			if msg := alipayNormalizeProvider(map[string]any{"provider": pm}); msg != "" {
				return nil, fmt.Errorf("支付宝渠道设置错误：%s", msg)
			}
			payload["provider"] = pm
		}
	}
	if stream {
		payload["stream"] = true
	}
	raw, err := encodeJSON(payload)
	if err != nil {
		return nil, err
	}
	headers := alipayUpstreamHeaders(cred.APIKey, stream)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: alipayEndpoint(src), Headers: headers, Payload: raw}, nil
}

// AlipayProviderInfo 支付宝某模型的可用厂商（来自公开模型目录）。
type AlipayProviderInfo struct {
	ProviderName        string `json:"provider_name"`
	ProviderDisplayName string `json:"provider_display_name,omitempty"`
	ProviderUID         string `json:"provider_uid,omitempty"`
}

// AlipayModelCatalogItem 支付宝公开模型目录条目（模型 + 厂商 + 价格）。
type AlipayModelCatalogItem struct {
	ID         string               `json:"id"`
	Name       string               `json:"name,omitempty"`
	Providers  []AlipayProviderInfo `json:"providers,omitempty"`
	InPrice    string               `json:"in_price,omitempty"`
	OutPrice   string               `json:"out_price,omitempty"`
	ContextLen int                  `json:"context_length,omitempty"`
	MaxTokens  int                  `json:"max_tokens,omitempty"`
}

// AlipayParseCatalog 解析支付宝公开模型目录 JSON：data.items 里的模型与 providers。
func AlipayParseCatalog(body []byte) []AlipayModelCatalogItem {
	var root struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &root) != nil {
		return nil
	}
	out := make([]AlipayModelCatalogItem, 0, len(root.Data.Items))
	for _, it := range root.Data.Items {
		name := strings.TrimSpace(strOf(it, "name"))
		if name == "" {
			continue
		}
		entry := AlipayModelCatalogItem{
			ID:   name,
			Name: strOf(it, "displayName"),
		}
		if v, ok := it["contextLength"].(float64); ok && v > 0 {
			entry.ContextLen = int(v)
		}
		if v, ok := it["maxTokens"].(float64); ok && v > 0 {
			entry.MaxTokens = int(v)
		}
		entry.InPrice = flString(it["inPrice"])
		entry.OutPrice = flString(it["outPrice"])
		arr, _ := it["providers"].([]any)
		for _, pv := range arr {
			pm, ok := pv.(map[string]any)
			if !ok {
				continue
			}
			pn := strings.TrimSpace(strOf(pm, "providerName"))
			if pn == "" {
				continue
			}
			entry.Providers = append(entry.Providers, AlipayProviderInfo{
				ProviderName:        pn,
				ProviderDisplayName: strOf(pm, "providerDisplayName"),
				ProviderUID:         strOf(pm, "providerUid"),
			})
		}
		out = append(out, entry)
	}
	return out
}

// flString 数字/字符串统一转成短字符串（价格字段个别是 number）。
func flString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%g", x)
	}
	return ""
}

// AlipayFetchCatalog 拉支付宝公开模型目录（供后台探测模型和厂商清单）。
func (a *App) AlipayFetchCatalog() ([]AlipayModelCatalogItem, string, error) {
	res := a.probeHTTP("GET", AlipayPublicCatalogURL, []HeaderKV{{"Accept", "application/json"}}, nil, 20*time.Second)
	if res.Err != nil {
		return nil, AlipayPublicCatalogURL, res.Err
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, AlipayPublicCatalogURL, fmt.Errorf("支付宝模型目录 HTTP %d", res.HTTP)
	}
	items := AlipayParseCatalog(res.Body)
	return items, AlipayPublicCatalogURL, nil
}

// AlipayProviderChoices 拉支付宝公开厂商列表（名称列表，供后台下拉展示）。
func (a *App) AlipayProviderChoices() ([]string, error) {
	res := a.probeHTTP("GET", AlipayPublicProviderURL, []HeaderKV{{"Accept", "application/json"}}, nil, 20*time.Second)
	if res.Err != nil {
		return nil, res.Err
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, fmt.Errorf("支付宝厂商列表 HTTP %d", res.HTTP)
	}
	var root struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if json.Unmarshal(res.Body, &root) != nil {
		return nil, fmt.Errorf("支付宝厂商列表不是合法 JSON")
	}
	out := make([]string, 0, len(root.Data))
	for _, d := range root.Data {
		if n := strings.TrimSpace(d.Name); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// AlipayProbeKey 验证支付宝 API Key 是否可用：调 /models（OpenAI 兼容接口）。
func (a *App) AlipayProbeKey(key string) (bool, string) {
	if !alipayKeyOK(key) {
		return false, "支付宝 API Key 格式不正确"
	}
	u := strings.TrimSuffix(AlipayDefaultChatURL, "/chat/completions") + "/models"
	res := a.probeHTTP("GET", u, []HeaderKV{{"Authorization", "Bearer " + key}, {"Accept", "application/json"}}, nil, 20*time.Second)
	if res.Err != nil {
		return false, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return false, fmt.Sprintf("上游 HTTP %d", res.HTTP)
	}
	return true, ""
}
