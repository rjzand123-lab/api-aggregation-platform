// 兼容策略：上游不支持某字段时怎么办
//
// 用户需求（2026-11-23 第二轮澄清，取代此前的 strict/convert/drop 三态）：
//
// 网关是「自动判断上游 + 自动判断客户端字段 + 自动转换」的中间层。
// 转换这件事本身**始终要做**——三档的区别只在于「转换失败之后怎么办」。
//
// 三档（密钥级，可逐字段覆盖）：
//
//	compat_passthrough  原样透传    不转换，客户端发什么就发什么。
//	                                上游报错就原样转给客户端。
//	                                想自己掌控请求体的人用这档。
//	compat_convert_only 仅转换      转换成上游认的形态；转不了就原样发送，
//	                                让上游自己裁决（报错原样回传）。默认档。
//	                                要语义准确、宁可失败也不要被悄悄改动的场景。
//	compat_ensure       转换+保底  转换成上游认的形态；转不了就丢弃该字段，
//	                                保证连接可用。
//	                                要「请求一定能跑通」的场景用这档。
//
// 为什么默认 compat_convert_only：转换是网关的本职（让客户端不必关心上游
// 差异），但**不该在转换失败时静默丢弃**——那会让客户端拿到与预期相反的
// 结果却无从察觉。默认档只做「尽力转换」，转不了就原样交给上游，
// 上游的报错会原样回传，用户能看见问题并自行决定是否切到 ensure。
// 「保证能用」是 opt-in 的，不是替用户做主的默认。
package app

import (
	"encoding/json"
	"strings"
)

// CompatPolicy 兼容策略
type CompatPolicy string

const (
	// CompatPassthrough 原样透传：不转换，上游报错就原样回传
	CompatPassthrough CompatPolicy = "passthrough"
	// CompatConvertOnly 仅转换：转不了就原样发送，让上游裁决
	CompatConvertOnly CompatPolicy = "convert_only"
	// CompatEnsure 转换 + 保底：转不了就丢弃该字段，保证连接可用
	CompatEnsure CompatPolicy = "ensure"
)

// legacyCompatAlias 旧三态（strict/convert/drop）→ 新三档
//
// 旧语义与新语义并非一一对应，按「用户当时想要的效果」就近映射：
//
//	strict  → passthrough   原样发送、不支持就报错，语义一致
//	convert → convert_only  旧 convert 名义上「先转换」，但实现里转不了就丢弃；
//	                        映射到新的「仅转换」——保留转换、不再静默丢弃
//	drop    → ensure        旧 drop 是「不转换直接丢」，新体系里没有这一档；
//	                        映射到 ensure（会先尝试转换，效果更好且不违背意图）
//
// 保留别名是为了不让任何已存在的配置在升级后变成非法值。
var legacyCompatAlias = map[string]CompatPolicy{
	"strict":  CompatPassthrough,
	"convert": CompatConvertOnly,
	"drop":    CompatEnsure,
}

// ClientKeyCompat 密钥的兼容配置
//
// 存在 client_keys.compat_json（JSON 对象）：
//
//	{"mode":"convert_only", "fields":{"thinking":"passthrough"}}
//
// mode 是总开关，fields 是逐字段覆盖（键为语义名）。
type ClientKeyCompat struct {
	// Mode 总开关
	Mode CompatPolicy
	// Fields 逐字段覆盖（语义 → 策略）
	Fields map[string]CompatPolicy
}

// ParseKeyCompat 从密钥行解析兼容配置
//
// 缺省（没配置）返回 CompatConvertOnly —— 即「仅做转换，转不了原样发送」。
func ParseKeyCompat(key map[string]any) ClientKeyCompat {
	out := ClientKeyCompat{Mode: CompatConvertOnly, Fields: map[string]CompatPolicy{}}
	if key == nil {
		return out
	}
	raw := strings.TrimSpace(strOf(key, "compat_json"))
	if raw == "" {
		return out
	}
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) != nil || doc == nil {
		return out
	}
	if m, ok := doc["mode"].(string); ok {
		if p := normalizeCompatPolicy(m); p != "" {
			out.Mode = p
		}
	}
	if fm, ok := doc["fields"].(map[string]any); ok {
		for k, v := range fm {
			s, _ := v.(string)
			if p := normalizeCompatPolicy(s); p != "" {
				out.Fields[strings.ToLower(strings.TrimSpace(k))] = p
			}
		}
	}
	return out
}

// normalizeCompatPolicy 归一策略名（非法值返回空串）
//
// 同时接受新三档与旧三态别名，旧配置升级后仍可用。
func normalizeCompatPolicy(s string) CompatPolicy {
	low := strings.ToLower(strings.TrimSpace(s))
	switch CompatPolicy(low) {
	case CompatPassthrough, CompatConvertOnly, CompatEnsure:
		return CompatPolicy(low)
	}
	if p, ok := legacyCompatAlias[low]; ok {
		return p
	}
	return ""
}

// PolicyFor 取某语义实际生效的策略（逐字段覆盖优先于总开关）
func (c ClientKeyCompat) PolicyFor(sem FieldSemantic) CompatPolicy {
	if p, ok := c.Fields[string(sem)]; ok {
		return p
	}
	if c.Mode == "" {
		return CompatConvertOnly
	}
	return c.Mode
}

// applyCompatPolicy 上游无法表达该语义时，按密钥策略处理
//
// 返回：(是否已处理 body, 说明, 拒绝文案, 引导文案)
//
// 三档的区别只在这里体现——转换本身由调用方（field_adapt.go）先做，
// 走到本函数说明「已经转过了，还是不行」。
func (a *App) applyCompatPolicy(
	ctx AdaptContext,
	codec FieldCodec,
	value any,
	cleaned map[string]any,
	form string,
) (handled bool, note string, reject string, hint string) {
	policy := ctx.Compat.PolicyFor(codec.Semantic())
	sem := string(codec.Semantic())
	label := compatFieldLabel(sem)

	switch policy {
	case CompatEnsure:
		// 转换 + 保底：丢掉该字段，保证请求能跑通。
		// cleaned 里该语义的字段已被调用方清掉，直接用它即可。
		return true, sem + "：上游无法表达，已丢弃「" + label + "」以保证请求可用", "", ""

	case CompatConvertOnly:
		// 仅转换：转不了就原样发送，让上游自己裁决。
		// 返回 handled=false 表示「不改 body」，调用方保留客户端原字段。
		return false, sem + "：上游无法表达「" + label +
			"」，按设置原样发送（可能被上游拒绝）", "", ""

	default: // CompatPassthrough
		// 原样透传：一个字都不动，上游报错原样回传。
		return false, sem + "：原样透传（不做转换）", "", ""
	}
}

// compatFieldLabel 字段的中文名（给用户看的）
func compatFieldLabel(sem string) string {
	switch FieldSemantic(sem) {
	case SemThinking:
		return "思考控制"
	case SemMaxTokens:
		return "输出上限"
	case SemStop:
		return "停止词"
	case SemOutputFormat:
		return "结构化输出"
	case SemToolChoice:
		return "工具调用策略"
	}
	return sem
}
