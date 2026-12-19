// Token 估算与上下文预算（模块 A）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"math"
)

// TokenMsgOverhead 每条消息的固定结构开销（role/分隔符等）
const TokenMsgOverhead = 4

// TokenCJKPerChar CJK 字符的 token 系数（token/字）
//
// 0.6 ≈ 1.67 字符/token，依据是线上实测 1.97 字符/token 再留约 20% 余量。
// 详见文件头「CJK 系数为什么是 0.6」。
const TokenCJKPerChar = 0.6

// 上下文预算常量
const (
	// CtxSafetyMargin 安全边际：窗口的 5%
	CtxSafetyMargin = 0.05
	// CtxMaxOutputCap 输出预留的硬上限（与 max_tokens 三字段截断一致）
	CtxMaxOutputCap = 65536
	// CtxProtectRatio 保护模式的预算比例：窗口的 60%
	CtxProtectRatio = 0.6
	// CtxFallbackMaxOutput 输出上限的**通用兜底值**（探测不到时用它）
// 详细决策记录已移入知识库与提交说明。
	CtxFallbackMaxOutput = 8192
	// CtxProbeMaxAttempts 输出上限的探测重试次数
	//
	// 需求：「一直探，直到探出来为止」，但同时给了上限「超过三次」。
	// 3 次是需求方明确给的数字，不要改。
	CtxProbeMaxAttempts = 3
)

// 上下文模式
//
// 自 2026-11-29 起，这三种模式**只决定「预算怎么算」**，
// 不决定「超限怎么处置」——超了是拒绝还是裁剪，只看 settings.context_trim_accept
// （判定入口 app.ctxTrimAllowed，见 contextaccept.go）。
const (
	CtxTransparent = 0 // 透明：预算 = 窗口 - 输出预留 - 5% 安全边际
	CtxProtect     = 2 // 保护：用更严格的预算（窗口的 60%），其余同平衡
)

// EstTokensText 估算一段文本的 token 数
//
// ratio：校准系数（字符/token），>0 时直接除，跳过字符构成估算。
func EstTokensText(text string, ratio *float64) int {
	var t tokCounter
	t.add(text)
	return tokensFrom(t.chars, t.bytes, ratio)
}

// EstTokensMessage 估算一条消息的 token 数（content + tool_calls + 结构开销）
// 详细决策记录已移入知识库与提交说明。
func EstTokensMessage(m any, ratio *float64) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	var t tokCounter
	addMessageText(mm, &t)
	return tokensFrom(t.chars, t.bytes, ratio) + TokenMsgOverhead
}

// addMessageText 把消息里所有计入 token 的文本逐段累加进 tokCounter。
//
// 与 messageChars 的区别：后者只数「字符个数」（供裁剪的字符预算用），
// 这里要保留真实字符构成（CJK/ASCII），因为 token 数与构成强相关。
func addMessageText(mm map[string]any, t *tokCounter) {
	if s, ok := mm["content"].(string); ok {
		t.add(s)
	} else if arr, ok := mm["content"].([]any); ok {
		for _, part := range arr {
			if pm, ok := part.(map[string]any); ok {
				if x, ok := pm["text"].(string); ok {
					t.add(x)
				}
			}
		}
	}
	if tcs, ok := mm["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			t.add(strOf(tcm, "id"))
			if fn, ok := tcm["function"].(map[string]any); ok {
				t.add(strOf(fn, "name"))
				t.add(strOf(fn, "arguments"))
			}
		}
	}
	// reasoning_content：历史消息里的思考过程（DeepSeek/部分中转把上一轮
	// 思考随 assistant 消息回传）。它会计入上游上下文，若不计入估算会
	// 低估请求大小 → 误以为没超窗口 → 上游静默截断。（2026-12-02 补漏）
	if rc, ok := mm["reasoning_content"].(string); ok {
		t.add(rc)
	}
}

// EstTokensMessages 估算一组消息的总 token
func EstTokensMessages(msgs []any, ratio *float64) int {
	total := 0
	for _, m := range msgs {
		total += EstTokensMessage(m, ratio)
	}
	return total
}

// EstTokensTools 估算 tools 定义的 token（用 JSON 长度按 4 字符/token）
func EstTokensTools(tools any) int {
	if tools == nil {
		return 0
	}
	b, err := encodeJSON(tools)
	if err != nil {
		return 0
	}
	return int(math.Ceil(float64(len(b)) / 4.0))
}

// CtxBudget 预算计算结果
type CtxBudget struct {
	// Tokens messages 预算（nil 表示窗口未知 → 不可能安全裁剪，只能走透明模式）
	Tokens  *int
	Window  *int
	Reserve int
	Mode    int
}

// ---- 合并自 contextbudget_part2.go ----

// 本文件由 contextbudget.go 按职责拆分而来（原文件超 200 行硬上限）。

// CtxBudgetFor 计算本次请求的 messages 预算（tokens）
// 详细决策记录已移入知识库与提交说明。
func (a *App) CtxBudgetFor(src map[string]any, model string, body map[string]any, mode int) CtxBudget {
	out := CtxBudget{Mode: mode}

	// 只读窗口：探测预算 input_budget_tokens 刻意**不参与**判定，原因见下。
	//
	// 用 ModelCapIntFor 而不是 ModelCapInt：请求链路上的 model 可能是**对外别名**，
	// 而能力列按源内**真名**录入。直接查别名行会读到 NULL，预算就此失效
	// （2026-11-30 实测：源 79 别名行窗口 NULL、真名行 1000000）。详见 modelcap_for.go。
	windowPtr := a.ModelCapIntFor(src, model, "context_window")
	maxOutPtr := a.ModelCapIntFor(src, model, "max_output_tokens")
	maxOut := 0
	if maxOutPtr != nil {
		maxOut = *maxOutPtr
	}
	// 预算的**唯一权威来源是人工配置的 context_window**。
// 详细决策记录已移入知识库与提交说明。
	if windowPtr == nil || *windowPtr <= 0 {
		return out
	}
	window := *windowPtr
	out.Window = &window

	// 输出预留：取客户端实际请求的输出量，模型上限只在客户端要得更多时才封顶
// 详细决策记录已移入知识库与提交说明。
	clientMax := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := body[f]; ok && v != nil {
			if n, ok := toIntStrict(v); ok && n > clientMax {
				clientMax = n
			}
		}
	}
	reserve := clientMax
	if reserve == 0 {
		// 客户端没声明输出量 → 按模型上限预留（保守）
		reserve = maxOut
	} else if maxOut > 0 && reserve > maxOut {
		// 客户端要得比模型能给的多 → 以模型上限为准
		reserve = maxOut
	}
	if reserve > CtxMaxOutputCap {
		reserve = CtxMaxOutputCap
	}
	out.Reserve = reserve

	// 预算公式（与 PHP ctx_budget 逐字一致）：
	//   budget = mode==protect ? floor(window*0.6) : window
	//   budget = floor(budget - reserve - budget*0.05)
	// 注意：这里**不扣 tools**——tools 的扣除发生在 ctx_apply 里。
	// 早期实现把两步合并，导致预算比 PHP 少 205 token（实测对拍发现）。
	budget := window
	if mode == CtxProtect {
		budget = int(math.Floor(float64(window) * CtxProtectRatio))
	}
	budget = int(math.Floor(float64(budget) - float64(reserve) - float64(budget)*CtxSafetyMargin))
	if budget < 0 {
		budget = 0
	}
	out.Tokens = &budget
	return out
}

// runeCount 字符数（等价 mb_strlen UTF-8）
func runeCount(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

// tokCounter 累加文本的「字符数 + 字节数」，不物化拼接后的字符串。
//
// token 估算只依赖 (chars, bytes) 两个量，而两者都对字符串拼接可加，
// 所以逐段累加与「先拼成一个大串再量」得到完全相同的数值——只是不再
// 为每条消息复制一份 content+tool_calls+reasoning 的整串（审查 07 中项 11）。
type tokCounter struct {
	chars int
	bytes int
}

func (t *tokCounter) add(s string) {
	t.chars += runeCount(s)
	t.bytes += len(s)
}

// tokensFrom 由 (chars, bytes) 算 token 数（EstTokensText 的纯计算核心）。
func tokensFrom(chars, bytes int, ratio *float64) int {
	if chars == 0 {
		return 0
	}
	if ratio != nil && *ratio > 0 {
		return int(math.Ceil(float64(chars) / *ratio))
	}
	// UTF-8 多字节额外字节数的一半 ≈ CJK 字符数
	cjk := int(math.Max(0, math.Min(float64(chars), float64(bytes-chars)/2)))
	return int(math.Ceil(float64(cjk)*TokenCJKPerChar + float64(chars-cjk)*0.25))
}
