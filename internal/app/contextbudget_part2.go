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

	// 输出预留：取客户端实际请求的输出量，模型上限只在客户端要得更多时才封顶
	//
	// 2026-11-30 修（审计实测发现）：原实现是
	//     reserve = max(模型 max_output_tokens, 客户端 max_tokens)
	// 于是模型上限**无条件**挤占输入空间。实测源 9：
	//     模型 max_output_tokens = 65536，客户端只请求 max_tokens = 64，
	//     预算仍被硬扣 65536 → 可用输入 183500，而客户端根本不需要这么多输出。
	// 上游同一份内容实测只算 159631 token、能吃 259387，网关却在 118918 就拒绝。
	//
	// 正确口径：
	//   - 客户端明确要了 N → 预留 N（不能少给，否则回复会被截断）
	//   - 客户端没要（没传 max_tokens）→ 按模型上限预留（它随时可能被用满）
	//   - 客户端要的比模型上限还大 → 按模型上限（多出的部分上游也给不了，
	//     已在 ClampMaxOutput 里封顶，这里再兜一次底）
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
