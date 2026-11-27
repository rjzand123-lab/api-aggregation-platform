// 通用的「上下文窗口 / 最大输出」识别器（2026-11-24）
//
// 为什么需要它：各反代协议与各厂商的模型目录结构完全不同——
//
//	标准 OpenAI 兼容：context_length / max_output_length
//	WorkBuddy      ：contextWindow.defaultLength / maxInputTokens / maxOutputTokens
//	Trae           ：context_window_tokens{dev,max} / max_tokens / prompt_max_tokens
//
// 逐个协议手写解析既慢又容易漏（每接一个新协议就要改一次代码）。
// 这里改成**按语义归一扫描**：不看字段属于哪个协议，只看字段名的语义
// 像不像「窗口大小」，以及值像不像一个合理的 token 数。
//
// 保守优先：识别错（把 max_tokens=4096 当成上下文窗口）比不识别更糟，
// 所以只接受「名字明确指向上下文窗口」的键，且值要落在合理区间。
package app

import (
	"sort"
	"strings"
)

// ctxWindowKeyPatterns 「看起来是上下文窗口」的键名（小写，按优先级）
//
// 顺序即优先级：越靠前越优先取。例如同时存在 context_length 与
// max_tokens 时，取前者——后者通常指「单次输出上限」。
var ctxWindowKeyPatterns = []string{
	"contextwindowtokens", // Trae: context_window_tokens
	"contextwindow",       // WorkBuddy: contextWindow（对象）
	"contextlength",       // OpenRouter / 标准: context_length
	"maxcontextlength",
	"maxcontexttokens",
	"maxinputtokens", // WorkBuddy 兜底
	"maxprompttokens",
	"promptmaxtokens", // Trae
	"inputtokenlimit",
	"inputbudgettokens",
	"maxmodellen", // vLLM: max_model_len
}

// maxOutKeyPatterns 「看起来是最大输出」的键名（小写，按优先级）
//
// 2026-11-27 补充三个常见写法（需求：能自动就自动，手动兜底）：
// maxnewtokens 是 HuggingFace/vLLM 系的叫法，completiontokenlimit 见于
// 少数聚合站，maxcompletions 是简写形式。
//
// **故意不收 max_tokens**：这个键在多数 OpenAI 兼容接口里表示
// 「本次请求的输出上限」（用户自己填的），把它当模型能力会得出
// 严重偏小的错误值——误命中比漏填更糟。
var maxOutKeyPatterns = []string{
	"maxoutputtokens",   // 归一后：maxOutputTokens / max_output_tokens
	"maxoutputlength",   // maxOutputLength / max_output_length
	"maxcompletiontokens", // max_completion_tokens（OpenAI 新版）
	"completiontokenlimit", // 少数聚合站
	"maxnewtokens",         // HuggingFace / vLLM
	"outputtokenlimit",
	"maxcompletions", // 简写形式
}

// 合理区间：小于 512 的多半不是上下文窗口（可能是温度、线程数之类）；
// 大于 2000 万的几乎不可能是真实窗口（避免把字节数当 token）。
const (
	ctxWindowMin = 512
	ctxWindowMax = 20_000_000
	maxOutMin    = 16
	maxOutMax    = 2_000_000
)

// ScanContextWindow 从任意 JSON 对象里识别上下文窗口
//
// 返回 0 表示没识别到（调用方据此跳过写入，绝不编造）。
func ScanContextWindow(obj map[string]any) int {
	return scanByPatterns(obj, ctxWindowKeyPatterns, ctxWindowMin, ctxWindowMax)
}

// ScanMaxOutput 从任意 JSON 对象里识别最大输出 token
func ScanMaxOutput(obj map[string]any) int {
	return scanByPatterns(obj, maxOutKeyPatterns, maxOutMin, maxOutMax)
}

// scanByPatterns 按键名优先级扫描，命中即返回
//
// 同一优先级内按键名排序遍历，保证结果稳定（Go map 遍历顺序随机，
// 不排序会导致同一份数据两次扫描结果不同）。
func scanByPatterns(obj map[string]any, patterns []string, lo, hi int) int {
	return scanByPatternsDepth(obj, patterns, lo, hi, 0)
}

// maxScanDepth 允许向下扫描的嵌套层数
//
// 2026-11-27 新增：原来只看顶层键，导致 OpenRouter 等上游的
// 「top_provider.max_completion_tokens」这类嵌套声明全部漏掉
// ——实测 max_output_tokens 覆盖率只有 12%，嵌套是主因之一。
//
// 只下潜一层：再深就是各厂商的自由结构，键名匹配的可靠性会明显下降，
// 误命中（把无关数字当上限）的代价比漏填更高。
const maxScanDepth = 1

func scanByPatternsDepth(obj map[string]any, patterns []string, lo, hi, depth int) int {
	if obj == nil {
		return 0
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, pat := range patterns {
		for _, k := range keys {
			if !strings.Contains(normalizeKey(k), pat) {
				continue
			}
			if n := ctxValueOf(obj[k], lo, hi); n > 0 {
				return n
			}
		}
	}
	// 顶层没命中：向下扫一层嵌套对象（见 maxScanDepth 的说明）
	if depth < maxScanDepth {
		for _, k := range keys {
			sub, ok := obj[k].(map[string]any)
			if !ok {
				continue
			}
			if n := scanByPatternsDepth(sub, patterns, lo, hi, depth+1); n > 0 {
				return n
			}
		}
	}
	return 0
}

// ctxValueOf 把值解析成合理区间内的正整数
//
// 支持三种形态（实测都出现过）：
//   - 数字：300000
//   - 对象：{dev: 256000, max: 1000000} / {defaultLength: 300000}
//   - 字符串数字："128000"
//
// 对象形态优先取 max（账号可用上限），其次 defaultLength（产品默认），最后 dev。
func ctxValueOf(v any, lo, hi int) int {
	switch x := v.(type) {
	case float64:
		n := int(x)
		if n >= lo && n <= hi {
			return n
		}
	case int:
		if x >= lo && x <= hi {
			return x
		}
	case int64:
		n := int(x)
		if n >= lo && n <= hi {
			return n
		}
	case string:
		n := atoiSafe(strings.TrimSpace(x))
		if n >= lo && n <= hi {
			return n
		}
	case map[string]any:
		// 嵌套对象：按「最能用」的键优先
		for _, sub := range []string{"max", "defaultLength", "maxTokens", "tokens", "dev", "value"} {
			if sv, ok := x[sub]; ok {
				if n := ctxValueOf(sv, lo, hi); n > 0 {
					return n
				}
			}
		}
		// 兜底：递归扫一层子键
		return scanByPatterns(x, ctxWindowKeyPatterns, lo, hi)
	}
	return 0
}

// normalizeKey 键名归一：转小写并去掉分隔符
//
// 为什么需要：不同上游写法差异极大——context_length / contextLength /
// context-window-tokens / max_output_tokens / maxOutputTokens。
// 统一去掉下划线、连字符、空格后再做包含匹配，一套模式覆盖全部写法。
func normalizeKey(k string) string {
	var sb strings.Builder
	sb.Grow(len(k))
	for _, r := range strings.ToLower(k) {
		if r == '_' || r == '-' || r == ' ' || r == '.' {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}
