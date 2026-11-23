// 兼容策略：上游不支持某字段时怎么办
//
// 用户需求（2026-11-23）：
//
//	密钥上要有兼容开关，控制「上游不支持某字段时」的行为。
//	默认是**原样发送**（不转换），只有开了开关才转换/舍弃。
//	字段相关的处理必须能说明「为什么」。
//
// 三种策略（密钥级，可逐字段覆盖）：
//
//	compat_strict（默认）  原样发送，上游拒绝就报错并引导用户去设置
//	compat_convert         先尝试转换成上游能理解的形态，转不了才舍弃
//	compat_drop            直接舍弃该字段，保证请求能跑通
//
// 为什么默认是 strict：静默舍弃字段会让客户端拿到与预期相反的结果
// （要关思考却拿到思考结果），比报错更难发现。宁可让用户明确选择。
package app

import (
	"encoding/json"
	"strings"
)

// CompatPolicy 兼容策略
type CompatPolicy string

const (
	// CompatStrict 原样发送，不支持就报错（默认）
	CompatStrict CompatPolicy = "strict"
	// CompatConvert 先转换，转不了才舍弃
	CompatConvert CompatPolicy = "convert"
	// CompatDrop 直接舍弃，保证请求能跑通
	CompatDrop CompatPolicy = "drop"
)

// ClientKeyCompat 密钥的兼容配置
//
// 存在 client_keys.compat_json（JSON 对象）：
//
//	{"mode":"convert", "fields":{"thinking":"drop"}}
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
// 缺省（没配置）返回 strict —— 即「原样发送」。
func ParseKeyCompat(key map[string]any) ClientKeyCompat {
	out := ClientKeyCompat{Mode: CompatStrict, Fields: map[string]CompatPolicy{}}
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
func normalizeCompatPolicy(s string) CompatPolicy {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "strict":
		return CompatStrict
	case "convert":
		return CompatConvert
	case "drop":
		return CompatDrop
	}
	return ""
}

// PolicyFor 取某语义实际生效的策略（逐字段覆盖优先于总开关）
func (c ClientKeyCompat) PolicyFor(sem FieldSemantic) CompatPolicy {
	if p, ok := c.Fields[string(sem)]; ok {
		return p
	}
	if c.Mode == "" {
		return CompatStrict
	}
	return c.Mode
}

// applyCompatPolicy 上游不支持该语义时，按密钥策略处理
//
// 返回：(是否已处理 body, 说明, 拒绝文案, 引导文案)
// 当策略为 strict 时返回拒绝文案；convert/drop 时返回说明且 handled=true。
func (a *App) applyCompatPolicy(
	ctx AdaptContext,
	codec FieldCodec,
	value any,
	cleaned map[string]any,
	form string,
) (handled bool, note string, reject string, hint string) {
	policy := ctx.Compat.PolicyFor(codec.Semantic())
	sem := string(codec.Semantic())

	// 该源明确不支持（FormNone）：任何渲染都没有意义，直接按策略处理
	if form == string(FormNone) {
		switch policy {
		case CompatDrop, CompatConvert:
			return true, sem + "：上游不支持该参数，已按密钥设置舍弃（" +
				compatFieldLabel(sem) + "）", "", ""
		default:
			msg, h := a.compatRejectMessage(ctx, codec, value)
			return false, "", msg, h
		}
	}

	switch policy {
	case CompatDrop:
		// 直接舍弃：cleaned 里该语义的字段已被清掉，直接用它
		return true, sem + "：上游不支持，已按密钥设置舍弃该字段（不影响其它参数）", "", ""

	case CompatConvert:
		// 先尝试转换：再渲染一次，看该源别的形态能不能表达
		if codec.Render(cleaned, value, form) {
			return true, sem + "：上游不支持原形态，已转换为 " + form + " 后发送", "", ""
		}
		// 转不了才舍弃
		return true, sem + "：上游无法表达该语义，已按密钥设置舍弃（转换失败）", "", ""

	default: // CompatStrict
		// 原样发送策略下，其实不该走到这里（上游不支持就不改写）；
		// 走到这里说明是「能力确认不支持」的情况，直接拒绝并引导设置。
		msg, h := a.compatRejectMessage(ctx, codec, value)
		return false, "", msg, h
	}
}

// compatRejectMessage 构造兼容策略为 strict 时的拒绝文案
//
// 必须说清三件事：哪个字段、上游为什么不支持、用户该去哪里改。
func (a *App) compatRejectMessage(ctx AdaptContext, codec FieldCodec, value any) (string, string) {
	sem := string(codec.Semantic())
	fieldTxt := compatFieldLabel(sem)

	// 思考语义的文案最具体（用户最常遇到）
	if codec.Semantic() == SemThinking {
		if intent, ok := value.(ThinkingIntent); ok {
			return a.thinkingDisableRejectMessage(ctx.Model, intent.Source)
		}
	}
	return "上游不支持参数「" + fieldTxt + "」（模型 " + ctx.Model + "）",
		"请在后台「密钥管理」中为该密钥开启兼容模式（自动舍弃或转换该字段），" +
			"或移除该参数后重试"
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
