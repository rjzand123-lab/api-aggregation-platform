// 输出上限（max_tokens）的封顶：让请求值不超过上游真实能给的量。
//
// ## 为什么需要这个（2026-11-27）
//
// 实测到的真实故障：源 79（WorkBuddy）的 deepseek-v4-flash
//
//	· 探测到的 max_output_tokens = 50000（已正确落库）
//	· 客户端请求 max_completion_tokens = 65536
//	· 结果：我们把一个**上游接不住**的数字发了出去
//
// 探测结果明明已经在库里，但请求路径从来没读过它——只用于上下文预算计算，
// 没用于封顶实际发出的 max_tokens。这就是「探了不用」。
//
// ## 需求口径（用户原话）
//
//	「该是什么样子就是什么样子……如果超过三次都没有探测出来，
//	 那么就取数值最通用的那一种填进去」
//
// 因此本文件做三件事：
//
//	① 探到的值 → 请求不得超过它（该是什么就是什么）
//	② 没探到 → 重试最多 3 次
//	③ 3 次都失败 → 用通用兜底值 CtxFallbackMaxOutput
//
// ## 为什么不在探测端写死，而在请求端封顶
//
// 探测是异步的、可能失败、可能过期；请求是同步的、必须每次都对。
// 在请求端封顶能兜住所有情形（探测没跑过、跑失败、结果过期），
// 而且不需要等待探测完成，不增加请求延迟。
package app

// 输出上限的来源标记（写日志与诊断用，便于回答「这个数字哪来的」）
const (
	// MaxOutFromProbe 来自 model_meta.max_output_tokens（探测或人工录入）
	MaxOutFromProbe = "probe"
	// MaxOutFromFallback 探测不到，用了通用兜底值
	MaxOutFromFallback = "fallback"
	// MaxOutFromWindow 没有输出上限，按上下文窗口的保守比例推导
	MaxOutFromWindow = "window"
	// MaxOutFromClient 上游上限未知，MaxOutputLimit 未给出具体上限
	MaxOutFromClient = "client"
	// MaxOutFromGlobalCap 上限未知，按全局硬上限 CtxMaxOutputCap 兜底
	MaxOutFromGlobalCap = "global_cap"
)

// MaxOutputLimit 解析某源+模型的输出上限，返回 (上限, 来源)
//
// 返回 0 表示「无可用上限」——调用方（ClampMaxOutput）此时按全局硬上限
// CtxMaxOutputCap 兜底，而不是完全放行。
// 这个方向是刻意的：没有依据时不要凭猜把用户的请求压小（那会无声截断回复）。
//
// 解析顺序（越靠前越可信）：
//
//	① 探测到/人工录入的 max_output_tokens  —— 该是什么就是什么
//	② 没有输出上限但有上下文窗口           —— 按窗口的保守比例推导
//	③ 两者都没有                          —— 通用兜底值 + 异步补探（最多 3 次）
//
// 为什么要有 ②：实测 qoder 的 13 个模型全都探到了 context_window、
// 却一个都没探到 max_output_tokens。若直接压到兜底的 8192，
// 一个 18 万窗口的模型会被限制成只能输出 8K——这是**新引入的伤害**，
// 比原来的「超一点」更糟。有窗口时按比例推，才是「该是什么就是什么」。
func (a *App) MaxOutputLimit(src map[string]any, model string) (int, string) {
	if src == nil {
		return 0, ""
	}
	sid := intOf(src, "id")
	if sid <= 0 {
		return 0, ""
	}
	// ① 已探测到（或人工录入）的输出上限
	// 别名感知：能力列按真名录入，model 可能是别名（见 modelcap_for.go）
	if p := a.ModelCapIntFor(src, model, "max_output_tokens"); p != nil && *p > 0 {
		return *p, MaxOutFromProbe
	}
	// ② 无输出上限但有窗口：按窗口比例推导
	//
	// 比例取 1/4：这是业界常见的保守默认（窗口的大部分要留给输入）。
	// 再与兜底值取较大者——窗口很小时不至于比兜底还小。
	if w := a.ModelCapIntFor(src, model, "context_window"); w != nil && *w > 0 {
		n := *w / 4
		if n < CtxFallbackMaxOutput {
			n = CtxFallbackMaxOutput
		}
		// 不超过全局硬上限，避免推出荒谬的大数
		if n > CtxMaxOutputCap {
			n = CtxMaxOutputCap
		}
		return n, MaxOutFromWindow
	}
	// ③ 都没有：不给出具体上限（返回 0，由调用方按全局硬上限兜底），
	//    并异步补探（不阻塞本次请求）。
	//
	// 2026-12-02 修（P0）：旧实现返回 CtxFallbackMaxOutput(8192) 并强制封顶，
	// 与本函数注释「返回 0 表示无可用上限，调用方应保持客户端原值不动」矛盾。
	// 后果：尚未探测/探测失败/model_meta 无对应行的源，客户端传 max_tokens=32768
	// 会被无声改成 8192，长文档/代码生成全部截断，客户端看到 finish_reason=length
	// 却不知自己被压了。没有依据时不凭猜改用户请求；探到后下次自然按 ①/② 生效。
	a.ScheduleMaxOutputProbe(sid, model)
	return 0, MaxOutFromClient
}

// ClampMaxOutput 把请求体里的 max_tokens 三字段封顶到上游上限
//
// 返回实际生效的上限值与来源；未改动请求体时返回 (0, "")。
//
// 三个字段一起处理：不同客户端用不同字段名（max_tokens / max_completion_tokens /
// max_output_tokens），只封一个会漏掉另外两个。
//
// 2026-12-09 修（审查 2.3）：上限未知时不再完全放行。
// 旧实现拿到 MaxOutputLimit 的 0 就直接 return，等于「没有探测数据的源上
// max_tokens=1e18 原样进上游」。现在未知时按全局硬上限 CtxMaxOutputCap
// 兜底：它足够大（65536），正常的 32768 之类原值不受影响，
// 只拦住荒谬的大数，因此不会重演 2026-12-02 那次「无声压到 8192」的伤害。
//
// 负数与 0 的处理（同一审查条目）：0 表示客户端未指定，放行不动；
// 负数不是合法输出长度，归零的语义是「不指定」而不是「输出 0 个 token」，
// 因此直接删掉该字段，避免把 -1 这种值送给上游换回一个 400。
func (a *App) ClampMaxOutput(body map[string]any, src map[string]any, model string) (int, string) {
	if body == nil {
		return 0, ""
	}
	limit, from := a.MaxOutputLimit(src, model)
	if limit <= 0 {
		limit, from = CtxMaxOutputCap, MaxOutFromGlobalCap
	}
	clamped := false
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		v, ok := body[f]
		if !ok || v == nil {
			continue
		}
		n, ok := toIntStrict(v)
		if !ok {
			continue
		}
		if n < 0 {
			// 负数归零 = 当作「未指定」：删字段而不是写 0，因为 0 在某些上游
			// 会被当成「输出 0 个 token」而报错。
			delete(body, f)
			continue
		}
		if n == 0 {
			continue
		}
		if n > limit {
			body[f] = limit
			clamped = true
		}
	}
	// 只删过负数字段时不算「封顶」：返回 0 让诊断袋别记一个假的 limit。
	if !clamped {
		return 0, ""
	}
	return limit, from
}
