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

	// 只读窗口：探测预算 input_budget_tokens 刻意**不参与**判定，原因见下。
	windowPtr := a.ModelCapInt(intOf(src, "id"), model, "context_window")
	maxOutPtr := a.ModelCapInt(intOf(src, "id"), model, "max_output_tokens")
	maxOut := 0
	if maxOutPtr != nil {
		maxOut = *maxOutPtr
	}
	// 预算的**唯一权威来源是人工配置的 context_window**。
	//
	// 2026-11-30 修（回归事故）：上一版把探测值 input_budget_tokens 当作
	// 「无窗口时的兜底预算」并且保留 Tokens 非 nil——于是它变成了**硬拒绝
	// 边界**，把网关自己的长会话直接拒掉（实测估算 111489 token 对预算
	// 84678，而 84678 = 探测值 85034 减 tools 356）。这是错的，两个理由：
	//
	//   ① 探测值只降不升。BackfillInputBudgets 走 writeInputBudgetIfTighter
	//      （SQL 条件为 IS NULL 或大于新值），一旦写入就永久停在历史最低
	//      水位，绝不会随模型实际能力上修。
	//   ② 探测值 = 历史最大成功 token × 安全系数，天生小于真实上限。
	//
	// 两者叠加，用它拒绝必然误杀：源 299 探测值 85034，而同一模型实际成功
	// 跑过 107719（request_logs 实测）。拿一个已知偏小的估值当硬墙，等于把
	// 本来能过的请求全部挡在门外。
	//
	// 正确口径：窗口未知 → **不产出预算**，由调用方原样放行（与
	// contexttrim.go「不知道上限就无从判断」的既定原则一致）。探测值仍留在
	// 库里供界面参考，不参与放行判定。宁可让上游报真实错误，也不用假预算
	// 误杀。
	if windowPtr == nil || *windowPtr <= 0 {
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
