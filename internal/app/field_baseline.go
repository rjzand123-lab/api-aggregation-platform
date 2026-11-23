// 内置字段形态基线（不做探测也有合理默认）
//
// 为什么需要基线（2026-11-23 实测依据）：
// 实测多个上游对 OpenAI 标准字段的接受度**高度一致**（Agents / 日日新 /
// 魔塔社区 三家样本）：
//
//	thinking.type / reasoning_effort / enable_thinking / preserve_thinking  三家全认
//	stop / max_completion_tokens / response_format / parallel_tool_calls    三家全认
//	service_tier / store / metadata / modalities / logprobs / user          三家全认
//
// 差异只在极少数：魔塔不认 stream_options（400）、日日新 top_p 无响应。
//
// 结论：**以 OpenAI 标准为默认基线**是正确的第一近似，能覆盖绝大多数源；
// 探测只用来补齐基线不准的少数派。这样「新加一个源、还没探测」时也有
// 合理行为，而不是一律「未知 → 原样透传」。
//
// 基线与探测的关系：
//
//	探测结果（redis）  ← 最高优先级，最准确
//	      ↓ 没有
//	内置基线（本文件） ← 按协议类型给默认
//	      ↓ 都没有
//	未知（原样透传）   ← able 保守，不改动
package app

// BaselineFieldForm 按上游协议给出某语义的默认字段形态
//
// proto 为协议名（openai / workbuddy / trae / …）。
// 返回空串表示「该协议下此语义无默认结论」，调用方按未知处理。
func BaselineFieldForm(proto string, sem FieldSemantic) string {
	switch normProto(proto) {
	case "openai":
		// OpenAI 兼容协议：绝大多数上游按官方规范实现
		return baselineOpenAI(sem)
	case "anthropic":
		return baselineAnthropic(sem)
	}
	// 反代/私有协议：不套用 OpenAI 基线（它们的语义体系不同，
	// 强行套用会破坏原有行为，见 field_adapt.go 的 relayProtoPassthrough）
	return ""
}

// baselineOpenAI OpenAI 兼容协议的默认形态
func baselineOpenAI(sem FieldSemantic) string {
	switch sem {
	case SemThinking:
		// 实测三家全认 thinking.type；这也是 DeepSeek/Anthropic 系最常见形态。
		//
		// 为什么不默认 reasoning_effort：它是「强度」字段，而「开关」
		// 用 thinking.type 表达能力更强（能明确 disabled）；强度另行叠加。
		return string(FormThinkingObject)
	case SemMaxTokens:
		// max_tokens 是 OpenAI 最古老也最通用的写法（新版 max_completion_tokens
		// 有部分上游不认，实测魔塔虽认但没必要冒险）
		return "max_tokens"
	case SemStop:
		return "stop"
	}
	return ""
}

// baselineAnthropic Anthropic 协议的默认形态
func baselineAnthropic(sem FieldSemantic) string {
	switch sem {
	case SemStop:
		// Anthropic 用 stop_sequences 而非 stop
		return "stop_sequences"
	}
	// 思考在 Anthropic 协议下由 anthropic.go 的专门转换处理，
	// 不走通用流水线（返回空即跳过）
	return ""
}

// normProto 协议名归一
func normProto(proto string) string {
	switch p := lowerTrim(proto); p {
	case "", "openai", "openai-compatible", "oai":
		return "openai"
	case "anthropic", "claude":
		return "anthropic"
	default:
		return p
	}
}

// lowerTrim 小写去空格（避免各调用点重复写 strings 调用）
func lowerTrim(s string) string {
	out := make([]rune, 0, len(s))
	started := false
	for _, r := range s {
		if !started && (r == ' ' || r == '\t' || r == '\n' || r == '\r') {
			continue
		}
		started = true
		if r >= 'A' && r <= 'Z' {
			r = r + ('a' - 'A')
		}
		out = append(out, r)
	}
	// 去掉尾部空白
	for len(out) > 0 {
		last := out[len(out)-1]
		if last == ' ' || last == '\t' || last == '\n' || last == '\r' {
			out = out[:len(out)-1]
			continue
		}
		break
	}
	return string(out)
}
