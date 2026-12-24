// 模型中心管理端类型与纯函数校验（能力定义、版本、上游模型、价格版本、快照）。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	scopePublic   = "public"
	scopeUpstream = "upstream"
)

// ModelDefinition model_definitions 表行。
type ModelDefinition struct {
	ID           int    `json:"id"`
	ModelKey     string `json:"model_key"`
	Scope        string `json:"scope"`
	Capabilities string `json:"capabilities"`
	Params       string `json:"params"`
	Source       string `json:"source"`
}

// ModelDefinitionInput 能力定义保存入参（ID=0 时按 scope+model_key 复用已有行）。
type ModelDefinitionInput struct {
	ID           int
	ModelKey     string
	Scope        string
	Capabilities string
	Params       string
	Source       string
}

// ModelVersion model_versions 表行。
type ModelVersion struct {
	ID                int     `json:"id"`
	ModelKey          string  `json:"model_key"`
	Scope             string  `json:"scope"`
	Version           string  `json:"version"`
	Status            int     `json:"status"`
	CapabilitiesDefID *int    `json:"capabilities_def_id"`
	EffectiveFrom     *string `json:"effective_from"`
	EffectiveTo       *string `json:"effective_to"`
}

// ModelVersionInput 版本保存入参。
type ModelVersionInput struct {
	ID                int
	ModelKey          string
	Scope             string
	Version           string
	Status            *int
	CapabilitiesDefID *int
	EffectiveFrom     *string
	EffectiveTo       *string
}

// UpstreamModel upstream_models 表行。
type UpstreamModel struct {
	ID           int    `json:"id"`
	ProviderID   int    `json:"provider_id"`
	UpstreamName string `json:"upstream_name"`
	ChannelID    *int   `json:"channel_id"`
	DisplayName  string `json:"display_name"`
	Status       int    `json:"status"`
}

// UpstreamModelInput 上游模型保存入参。
type UpstreamModelInput struct {
	ID           int
	ProviderID   int
	UpstreamName string
	ChannelID    *int
	DisplayName  string
	Status       *int
}

// ModelPriceVersion model_price_versions 表行。
type ModelPriceVersion struct {
	ID            int     `json:"id"`
	ModelKey      string  `json:"model_key"`
	Scope         string  `json:"scope"`
	PriceRuleID   int     `json:"price_rule_id"`
	Version       string  `json:"version"`
	EffectiveFrom string  `json:"effective_from"`
	EffectiveTo   *string `json:"effective_to"`
	CreatedAt     string  `json:"created_at"`
}

// ModelPriceVersionInput 价格版本保存入参。
type ModelPriceVersionInput struct {
	ID            int
	ModelKey      string
	Scope         string
	PriceRuleID   int
	Version       string
	EffectiveFrom string
	EffectiveTo   *string
}

// ModelCapabilitySnapshot 能力快照只读行。
type ModelCapabilitySnapshot struct {
	ID             int    `json:"id"`
	ProviderID     *int   `json:"provider_id"`
	ChannelID      *int   `json:"channel_id"`
	UpstreamModel  string `json:"upstream_model"`
	Version        string `json:"version"`
	Capabilities   string `json:"capabilities"`
	CapabilityHash string `json:"capability_hash"`
	CapturedFrom   string `json:"captured_from"`
	CreatedAt      string `json:"created_at"`
}

// ---- 纯函数校验辅助 ----

func mcNormalizeScope(raw, def string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		s = def
	}
	return s, s == scopePublic || s == scopeUpstream
}

func mcNormalizeJSONObject(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return "", false
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", false
	}
	return string(b), true
}

func mcParseDateTime(raw string) (time.Time, bool) {
	layouts := []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", time.RFC3339, "2006-01-02"}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, raw, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func mcNormalizeDateTime(raw string) (string, time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" || strings.HasPrefix(raw, "0000-00-00") {
		return "", time.Time{}, false
	}
	t, ok := mcParseDateTime(raw)
	if !ok {
		return "", time.Time{}, false
	}
	return t.Format("2006-01-02 15:04:05"), t, true
}

// mcNormalizeOptionalTimeRange 归一可选起止时间；fromRequired 时开始时间必填。
func mcNormalizeOptionalTimeRange(fromRaw, toRaw string, fromRequired bool) (*string, *string, string) {
	var fromPtr, toPtr *string
	var ft, tt time.Time
	if f := strings.TrimSpace(fromRaw); f != "" {
		s, t, ok := mcNormalizeDateTime(f)
		if !ok {
			return nil, nil, "生效开始时间格式错误，应为 YYYY-MM-DD HH:MM:SS"
		}
		fromPtr, ft = &s, t
	} else if fromRequired {
		return nil, nil, "生效开始时间不能为空"
	}
	if ts := strings.TrimSpace(toRaw); ts != "" {
		s, t, ok := mcNormalizeDateTime(ts)
		if !ok {
			return nil, nil, "生效结束时间格式错误，应为 YYYY-MM-DD HH:MM:SS"
		}
		toPtr, tt = &s, t
	}
	if fromPtr != nil && toPtr != nil && !tt.After(ft) {
		return nil, nil, "生效结束时间必须晚于开始时间"
	}
	return fromPtr, toPtr, ""
}

func mcPtrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ValidateModelDefinitionInput 纯函数校验能力定义入参。
func ValidateModelDefinitionInput(in ModelDefinitionInput) (ModelDefinitionInput, string) {
	in.ModelKey = strings.TrimSpace(in.ModelKey)
	in.Source = strings.ToLower(strings.TrimSpace(in.Source))
	scope, ok := mcNormalizeScope(in.Scope, scopePublic)
	if !ok {
		return in, "scope 只能是 public 或 upstream"
	}
	in.Scope = scope
	if in.ModelKey == "" {
		return in, "模型键不能为空"
	}
	if len([]rune(in.ModelKey)) > 191 {
		return in, "模型键过长（上限 191 字符）"
	}
	capJSON, ok := mcNormalizeJSONObject(in.Capabilities)
	if !ok {
		return in, "能力定义必须是合法的 JSON 对象"
	}
	in.Capabilities = capJSON
	paramsJSON, ok := mcNormalizeJSONObject(in.Params)
	if !ok {
		return in, "扩展参数必须是合法的 JSON 对象"
	}
	in.Params = paramsJSON
	switch in.Source {
	case "":
		in.Source = "manual"
	case "manual", "probe", "declared":
	default:
		return in, "来源只能是 manual、probe 或 declared"
	}
	return in, ""
}

// ValidateModelVersionInput 纯函数校验模型版本入参。
func ValidateModelVersionInput(in ModelVersionInput) (ModelVersionInput, string) {
	in.ModelKey = strings.TrimSpace(in.ModelKey)
	in.Version = strings.TrimSpace(in.Version)
	scope, ok := mcNormalizeScope(in.Scope, scopeUpstream)
	if !ok {
		return in, "scope 只能是 public 或 upstream"
	}
	in.Scope = scope
	if in.ModelKey == "" {
		return in, "模型键不能为空"
	}
	if len([]rune(in.ModelKey)) > 191 {
		return in, "模型键过长（上限 191 字符）"
	}
	if in.Version == "" {
		return in, "版本标识不能为空"
	}
	if len([]rune(in.Version)) > 64 {
		return in, "版本标识过长（上限 64 字符）"
	}
	if in.Status != nil && *in.Status != 0 && *in.Status != 1 {
		return in, "状态只能是 0（历史）或 1（当前）"
	}
	if in.CapabilitiesDefID != nil && *in.CapabilitiesDefID <= 0 {
		return in, "能力定义 ID 必须大于 0"
	}
	from, to, msg := mcNormalizeOptionalTimeRange(mcPtrStr(in.EffectiveFrom), mcPtrStr(in.EffectiveTo), false)
	if msg != "" {
		return in, msg
	}
	in.EffectiveFrom, in.EffectiveTo = from, to
	return in, ""
}

// ValidateUpstreamModelInput 纯函数校验上游模型入参。
func ValidateUpstreamModelInput(in UpstreamModelInput) (UpstreamModelInput, string) {
	in.UpstreamName = strings.TrimSpace(in.UpstreamName)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.ProviderID <= 0 {
		return in, "供应商 ID 必须大于 0"
	}
	if in.UpstreamName == "" {
		return in, "上游模型名不能为空"
	}
	if len([]rune(in.UpstreamName)) > 191 {
		return in, "上游模型名过长（上限 191 字符）"
	}
	if in.ChannelID != nil && *in.ChannelID <= 0 {
		return in, "渠道 ID 必须大于 0"
	}
	if len([]rune(in.DisplayName)) > 191 {
		return in, "展示名过长（上限 191 字符）"
	}
	if in.Status != nil && *in.Status != 0 && *in.Status != 1 {
		return in, "状态只能是 0（停用）或 1（启用）"
	}
	return in, ""
}

// ValidateModelPriceVersionInput 纯函数校验价格版本入参。
func ValidateModelPriceVersionInput(in ModelPriceVersionInput) (ModelPriceVersionInput, string) {
	in.ModelKey = strings.TrimSpace(in.ModelKey)
	in.Version = strings.TrimSpace(in.Version)
	in.EffectiveFrom = strings.TrimSpace(in.EffectiveFrom)
	scope, ok := mcNormalizeScope(in.Scope, scopePublic)
	if !ok {
		return in, "scope 只能是 public 或 upstream"
	}
	in.Scope = scope
	if in.ModelKey == "" {
		return in, "模型键不能为空"
	}
	if len([]rune(in.ModelKey)) > 191 {
		return in, "模型键过长（上限 191 字符）"
	}
	if in.PriceRuleID <= 0 {
		return in, "价格规则 ID 必须大于 0"
	}
	if len([]rune(in.Version)) > 64 {
		return in, "版本标识过长（上限 64 字符）"
	}
	from, to, msg := mcNormalizeOptionalTimeRange(in.EffectiveFrom, mcPtrStr(in.EffectiveTo), true)
	if msg != "" {
		return in, msg
	}
	if from == nil {
		return in, "生效开始时间不能为空"
	}
	in.EffectiveFrom, in.EffectiveTo = *from, to
	return in, ""
}
