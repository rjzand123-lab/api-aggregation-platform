// 本文件由 contextbudget.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"math"
)

// CtxBudgetFor 计算本次请求的 messages 预算（tokens）
//
// 预算模型：
//
//	input_budget = context_window
//	             - max(模型 max_output_tokens, 客户端 max_tokens)（封顶 65536）
//	             - 5% 安全边际
//	messages 预算 = input_budget - estimated(tools)
//
// system 由裁剪算法自己计入 messages 预算，这里不重复扣减。
func (a *App) CtxBudgetFor(src map[string]any, model string, body map[string]any, mode int) CtxBudget {
	out := CtxBudget{Mode: mode}

	// 模型级显式预算优先（运营已实测过该模型的预算时直接用它，不再推算）
	explicit := a.ModelCapInt(intOf(src, "id"), model, "input_budget_tokens")
	windowPtr := a.ModelCapInt(intOf(src, "id"), model, "context_window")
	maxOutPtr := a.ModelCapInt(intOf(src, "id"), model, "max_output_tokens")
	maxOut := 0
	if maxOutPtr != nil {
		maxOut = *maxOutPtr
	}
	if explicit != nil && *explicit > 0 {
		v := *explicit
		out.Tokens = &v
		out.Window = windowPtr
		out.Reserve = maxOut
		return out
	}
	if windowPtr == nil || *windowPtr <= 0 {
		// 窗口未知：不可能安全裁剪
		return out
	}
	window := *windowPtr
	out.Window = &window

	// 输出预留：模型上限与客户端请求取较大者，封顶 65536
	reserve := maxOut
	clientMax := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := body[f]; ok && v != nil {
			if n, ok := toIntStrict(v); ok && n > clientMax {
				clientMax = n
			}
		}
	}
	if clientMax > reserve {
		reserve = clientMax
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

// stringsRepeat 生成 n 个 x（用于复用字符级估算；避免为估算单独造字符串的开销路径）
func stringsRepeat(s string, n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*len(s))
	for i := 0; i < n; i++ {
		b = append(b, s...)
	}
	return string(b)
}
