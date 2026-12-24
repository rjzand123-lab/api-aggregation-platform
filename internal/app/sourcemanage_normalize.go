// 保存用户自有源的入参归一化与校验；校验失败返回 errMsg，不写库。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// sourceNameMaxLen 源名称长度上限（按字符）
//
// api_sources.name 是 varchar(100)；收窄到 60 是展示口径（渠道列表一列要放得下），
// 列宽只是最后一道防线。与用户端密钥名（internal/httpsrv 的 maxKeyNameLen）
// 取同一个数，避免「两处名字一个能填 60、一个能填 100」这种不一致。
const sourceNameMaxLen = 60

// saveSourceNormalized 归一化后的可入库字段
type saveSourceNormalized struct {
	proto       string
	baseURL     string
	rateLimit   string
	modelsJSON  []byte
	visionJSON  []byte
	mapJSON     []byte
	headersJSON []byte
	alipayJSON  string
	aliasesJSON []byte
	aliases     map[string]string
	// 阶段 3 扩展列归一值（nil = 写 NULL；仅 Set 的字段使用）
	disabledAt  *string
	modelMapCap *string
}

// normalizeSaveSource 校验并归一化保存源的入参
//
// 返回 (归一化结果, 错误文案)；错误文案非空时调用方应直接回给前端。
func normalizeSaveSource(in SaveSourceInput) (saveSourceNormalized, string) {
	var out saveSourceNormalized

	if strings.TrimSpace(in.Name) == "" {
		return out, "名称不能为空"
	}
	// 名称长度按字符收窄到 60（api_sources.name 是 varchar(100)），防截断/保存失败。
	if len([]rune(strings.TrimSpace(in.Name))) > sourceNameMaxLen {
		return out, "源名称不能超过 60 个字符"
	}
	// 协议白名单：openai/anthropic/alipay 及反代协议；未知值统一回落 openai。
	out.proto = "openai"
	raw := strings.ToLower(strings.TrimSpace(in.Protocol))
	if raw == "anthropic" {
		out.proto = "anthropic"
	} else if raw == "alipay" {
		out.proto = "alipay"
	} else if RelayProtocols()[raw] {
		out.proto = raw
	}
	if out.proto == "openai" && strings.Contains(strings.ToLower(strings.TrimSpace(in.BaseURL)), "maas-api.antdigital.com") {
		out.proto = "alipay"
	}

	// SSRF 防护：先归一化 base_url 再校验，确保校验对象就是实际落库/发出的地址。
	in.BaseURL = NormalizeBaseURL(in.BaseURL, out.proto)
	out.baseURL = in.BaseURL
	rateLimit, msg := normalizeSourceURLsAndRateLimit(in)
	if msg != "" {
		return out, msg
	}
	out.rateLimit = rateLimit
	if out.proto == "alipay" {
		alipayJSON, msg := AlipaySettingsJSON(in.AlipayJSON)
		if msg != "" {
			return out, msg
		}
		out.alipayJSON = alipayJSON
	}

	// 附加请求头的键名黑名单（审查 06 🟡6）：必须在**保存时**就报错。
	// 运行期静默跳过会让管理员以为配上了却毫无效果，更糟的是
	// 「覆盖 Authorization」这类配置本来就不该被允许存在。
	if msg := ValidateExtraHeaders(in.ExtraHeaders); msg != "" {
		return out, msg
	}

	if msg := marshalSourceJSON(&out, in); msg != "" {
		return out, msg
	}

	// 模块 F：别名表归一化 + 校验
	aliases, aliasesJSON, aliasErr := normalizeSourceAliases(in)
	if aliasErr != "" {
		return out, aliasErr
	}
	out.aliases = aliases
	out.aliasesJSON = aliasesJSON
	if msg := validateSourceExtInput(in, &out); msg != "" {
		return out, msg
	}
	return out, ""
}

// validateSourceExtInput 校验阶段 3 渠道扩展列入参（未提交的字段不校验），
// 并把需要转 NULL/规范格式的两个文本列写进 out。
func validateSourceExtInput(in SaveSourceInput, out *saveSourceNormalized) string {
	if in.PreserveFeatureFlags {
		// 用户端表单没有这些控件，整体保持库中原值。
		return ""
	}
	if in.ProviderIDSet && in.ProviderID < 0 {
		return "供应商 ID 不合法"
	}
	if in.WeightSet && in.Weight < 0 {
		return "渠道权重不能为负数"
	}
	if in.ConnectTimeoutMsSet && in.ConnectTimeoutMs < 0 {
		return "连接超时不能为负数"
	}
	if in.MaxConnsSet && in.MaxConns < 0 {
		return "最大连接数不能为负数"
	}
	if in.StatusReasonSet && len([]rune(strings.TrimSpace(in.StatusReason))) > 120 {
		return "状态原因不能超过 120 个字符"
	}
	if in.DisabledAtSet {
		p, msg := normalizeSourceDisabledAt(in.DisabledAt)
		if msg != "" {
			return msg
		}
		out.disabledAt = p
	}
	if in.ModelMapCapabilitySet {
		p, msg := normalizeCapabilityJSON(in.ModelMapCapability)
		if msg != "" {
			return msg
		}
		out.modelMapCap = p
	}
	return ""
}

// normalizeSourceDisabledAt 禁用时间：空串→NULL；非空须为可解析时间并规范化为 datetime。
func normalizeSourceDisabledAt(raw string) (*string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ""
	}
	t, ok := parseExpiresAtTime(raw)
	if !ok {
		return nil, "禁用时间格式错误，应为 YYYY-MM-DD HH:MM:SS"
	}
	s := t.In(time.Local).Format("2006-01-02 15:04:05")
	return &s, ""
}

// normalizeCapabilityJSON 模型映射能力列：空→NULL；非空必须是 JSON 对象。
func normalizeCapabilityJSON(raw string) (*string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, "模型映射能力必须是 JSON 对象"
	}
	return &raw, ""
}

// normalizeSourceURLsAndRateLimit SSRF 防护与限流状态码归一
//
// SSRF 防护：用户端是主要攻击面，BaseURL/BalanceURL 都必须过 URL 白名单校验。
// 限流码：逗号分隔的 400-599，非法值直接拒绝（不静默丢弃，否则用户以为配上了）。
func normalizeSourceURLsAndRateLimit(in SaveSourceInput) (string, string) {
	if msg := UrlGuardError(in.BaseURL, "API 地址"); msg != "" {
		return "", msg
	}
	if strings.TrimSpace(in.BalanceURL) != "" {
		if msg := UrlGuardError(in.BalanceURL, "余额查询URL"); msg != "" {
			return "", msg
		}
	}
	rateLimit := strings.TrimSpace(in.RateLimit)
	if rateLimit != "" {
		parsed, ok := ParseRateLimitCodes(rateLimit)
		if !ok {
			return "", "限流状态码格式错误：仅支持逗号分隔的 400-599，例如 429,503"
		}
		rateLimit = strings.Join(parsed, ",")
	}
	return rateLimit, ""
}

// marshalSourceJSON 把各列表/映射列序列化为 JSON 文本
func marshalSourceJSON(out *saveSourceNormalized, in SaveSourceInput) string {
	var err error
	if out.modelsJSON, err = json.Marshal(in.Models); err != nil {
		return "模型列表格式错误"
	}
	if out.visionJSON, err = json.Marshal(in.VisionModels); err != nil {
		return "视觉模型列表格式错误"
	}
	if out.mapJSON, err = json.Marshal(in.ModelMap); err != nil {
		return "模型映射格式错误"
	}
	if out.headersJSON, err = json.Marshal(in.ExtraHeaders); err != nil {
		return "附加请求头格式错误"
	}
	return ""
}

// normalizeSourceAliases 归一化并校验模型别名表；别名必须落在已启用模型上。
func normalizeSourceAliases(in SaveSourceInput) (map[string]string, []byte, string) {
	aliases, aliasErr := NormalizeAliasMap(in.ModelAliases)
	if aliasErr != "" {
		return nil, nil, aliasErr
	}
	if len(aliases) > 0 {
		declared := make(map[string]bool, len(in.Models))
		for _, m := range in.Models {
			declared[m] = true
		}
		for model := range aliases {
			if !declared[model] {
				return nil, nil, "别名指向的模型「" + model + "」不在本源的模型列表里（请先勾选该模型再配别名）"
			}
		}
	}
	b, err := json.Marshal(aliases)
	if err != nil {
		return nil, nil, "模型别名格式错误"
	}
	if aliases == nil {
		b = []byte("{}")
	}
	return aliases, b, ""
}
