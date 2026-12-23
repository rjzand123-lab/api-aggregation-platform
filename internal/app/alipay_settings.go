// 支付宝 MaaS 渠道级设置：存于 api_sources.alipay_json，按模型配置默认厂商路由。
package app

import (
	"encoding/json"
	"strings"
)

// AlipaySettings 支付宝渠道设置：models[模型ID] = 该模型默认可选厂商优先顺序。
type AlipaySettings struct {
	Models map[string][]string `json:"models,omitempty"`
}

// alipaySettingsModelKey 只接受非空模型名（与模型目录里的 name/id 对照）。
func alipaySettingsModelKey(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '/' || c == ':' {
			continue
		}
		return false
	}
	return true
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
		if k != "models" {
			return nil, "支付宝设置只支持 models 字段"
		}
	}
	s := &AlipaySettings{}
	rawModels, ok := m["models"]
	if !ok || rawModels == nil {
		return s, ""
	}
	maps, ok := rawModels.(map[string]any)
	if !ok {
		return nil, "支付宝设置 models 必须是对象：{模型ID:[厂商...]}"
	}
	if len(maps) > 500 {
		return nil, "支付宝设置模型数量过多"
	}
	s.Models = make(map[string][]string, len(maps))
	for model, v := range maps {
		if !alipaySettingsModelKey(model) {
			return nil, "支付宝设置模型名不合法：" + model
		}
		arr, ok := v.([]any)
		if !ok {
			return nil, "支付宝设置 " + model + " 的厂商列表必须是数组"
		}
		list := make([]string, 0, len(arr))
		seen := map[string]bool{}
		for _, it := range arr {
			ps, ok := it.(string)
			if !ok {
				return nil, "支付宝设置 " + model + " 的厂商列表必须是非空字符串数组"
			}
			ps = strings.TrimSpace(ps)
			if !alipayProviderNameOK(ps) {
				return nil, "支付宝设置 " + model + " 的厂商名不合法：" + ps
			}
			if !seen[ps] {
				seen[ps] = true
				list = append(list, ps)
			}
		}
		if len(list) > 0 {
			s.Models[model] = list
		}
	}
	return s, ""
}

// AlipaySettingsJSON 将支付宝设置归一化为 JSON 文本（无设置返回空串）。
func AlipaySettingsJSON(raw string) (string, string) {
	s, msg := AlipayParseSettings(raw)
	if msg != "" {
		return "", msg
	}
	if s == nil || len(s.Models) == 0 {
		return "", ""
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "", "支付宝设置格式错误"
	}
	return string(b), ""
}

// AlipayProviderOrderForModel 返回该模型渠道默认厂商优先顺序（无则 nil）。
func AlipayProviderOrderForModel(src map[string]any, model string) []string {
	sett, _ := AlipayParseSettings(strOf(src, "alipay_json"))
	if sett == nil {
		return nil
	}
	return sett.Models[strings.TrimSpace(model)]
}
