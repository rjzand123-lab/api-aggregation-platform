// 支付宝 MaaS 渠道级设置：存于 api_sources.alipay_json，默认厂商路由策略。
package app

import (
	"encoding/json"
	"strings"
)

// AlipaySettings 支付宝渠道设置（protocol=alipay 的源级默认，客户端显式传 provider 时以客户端为准）。
type AlipaySettings struct {
	Provider map[string]any `json:"provider,omitempty"`
}

// AlipayParseSettings 解析并校验 api_sources.alipay_json；空值返回 nil。
func AlipayParseSettings(raw string) (*AlipaySettings, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil, "支付宝设置格式错误：需为 JSON 对象"
	}
	for k := range m {
		if k != "provider" {
			return nil, "支付宝设置只支持 provider 字段"
		}
	}
	s := &AlipaySettings{}
	if p, ok := m["provider"]; ok {
		pm, ok := p.(map[string]any)
		if !ok {
			return nil, "支付宝设置 provider 必须是对象"
		}
		if msg := alipayNormalizeProvider(map[string]any{"provider": pm}); msg != "" {
			return nil, msg
		}
		if msg := alipayProviderListField(pm, "only"); msg != "" {
			return nil, msg
		}
		if _, ok := pm["only"]; !ok {
			if _, ok2 := pm["order"]; !ok2 {
				return nil, "支付宝设置 provider 至少要包含 only 或 order"
			}
		}
		s.Provider = pm
	}
	return s, ""
}

// AlipaySettingsJSON 将支付宝设置归一化为 JSON 文本（无设置返回空串）。
func AlipaySettingsJSON(raw string) (string, string) {
	var m map[string]any
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return "", "支付宝设置格式错误：需为 JSON 对象"
		}
	}
	if len(m) == 0 {
		return "", ""
	}
	if _, msg := AlipayParseSettings(raw); msg != "" {
		return "", msg
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", "支付宝设置格式错误"
	}
	return string(b), ""
}
