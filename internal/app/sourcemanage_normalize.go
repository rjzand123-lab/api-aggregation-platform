// 保存用户自有源的入参归一化与校验。
//
// 从 sourcemanage_part2.go 的 SaveUserSource 抽出（原函数 209 行，超 50 行硬上限）。
// 这里只做「把前端提交的原始值变成可安全入库的值」：
// 协议白名单、SSRF 防护、限流码校验、各 JSON 列序列化、别名归一与合法性校验。
// 校验失败一律返回 errMsg（调用方原样回给前端），不写库。
package app

import (
	"encoding/json"
	"strings"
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
	aliasesJSON []byte
	aliases     map[string]string
}

// normalizeSaveSource 校验并归一化保存源的入参
//
// 返回 (归一化结果, 错误文案)；错误文案非空时调用方应直接回给前端。
func normalizeSaveSource(in SaveSourceInput) (saveSourceNormalized, string) {
	var out saveSourceNormalized

	if strings.TrimSpace(in.Name) == "" {
		return out, "名称不能为空"
	}
	// 名称长度：api_sources.name 是 varchar(100)，按字符收窄到 60。
	// 不校验时超长值要么被 MySQL 截断（用户下次编辑看到的名字与填的不同），
	// 要么整条保存失败而错误文案只有「保存失败」。
	if len([]rune(strings.TrimSpace(in.Name))) > sourceNameMaxLen {
		return out, "源名称不能超过 60 个字符"
	}
	// 协议白名单：普通通道只有 openai/anthropic，但**反代渠道必须原样保留**。
	//
	// 早期这里只认 anthropic、其余一律写成 openai，后果是：在后台「反代渠道」页
	// 新增或编辑一个 Trae/Qoder 渠道并保存，protocol 被改成 openai —— 该源立刻
	// 掉出反代清单（relay_sources 查不到）、选源时被当普通源、凭据也不再按反代
	// 协议解析，等于点一次「保存」就把渠道打坏。PHP 侧 source-manage.php 的判定是
	// `($protocol === 'anthropic' || relay_is_relay_protocol($protocol))`，这里对齐。
	out.proto = "openai"
	raw := strings.ToLower(strings.TrimSpace(in.Protocol))
	if raw == "anthropic" {
		out.proto = "anthropic"
	} else if RelayProtocols()[raw] {
		out.proto = raw
	}

	// SSRF 防护 + 限流码校验
	//
	// 2026-11-27 顺序调整：**先归一化 base_url，再校验**。
	// 归一化会补全/去重路径后缀（见 baseurl.go），若先校验再补全，
	// 校验的是用户原始输入、实际发出去的是补全后的地址——两者不一致，
	// 等于 SSRF 白名单校验可以被「先写合法地址再靠补全改成别的」绕过。
	// 先归一化则校验对象就是最终落库值，不存在这个缺口。
	in.BaseURL = NormalizeBaseURL(in.BaseURL, out.proto)
	out.baseURL = in.BaseURL
	rateLimit, msg := normalizeSourceURLsAndRateLimit(in)
	if msg != "" {
		return out, msg
	}
	out.rateLimit = rateLimit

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
	return out, ""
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

// normalizeSourceAliases 归一化并校验模型别名表
//
// 校验失败直接拒存，避免坏配置进库后变成「请求莫名 404 / 莫名打到另一个模型」
// 这种线上难排查问题。
//
// 别名落在已启用的模型上才有意义：未在 models 里声明的模型不会参与路由，
// 静默丢弃会让人误以为配好了却没生效，这里直接提示。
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
