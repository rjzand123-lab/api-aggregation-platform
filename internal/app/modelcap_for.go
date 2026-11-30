// 模型能力的「别名感知」读取
//
// ## 为什么需要这一层（2026-11-30 审计实测确认）
//
// model_meta 的能力列（context_window / max_output_tokens / context_mode /
// supports_tools）是按**源内真名**录入的，而请求链路上传下来的 model
// 往往是**对外别名**（family 模式下 SelectFamilyModel 返回的就是别名）。
//
// 生产库实测证据：
//
//	源 79 WorkBuddy
//	  deepseek-flash     （别名行）context_window = NULL       ← 预算查这行
//	  deepseek-v4-flash  （真名行）context_window = 1000000    ← 配置在这行
//	源 299 qoder
//	  deepseek-flash     （别名行）context_window = NULL
//	  dfmodel            （真名行）context_window = 180000
//
// 后果：CtxBudgetFor 读不到窗口 → Tokens=nil → 超限不判定 → 原样放行。
// 源 79 因此出现「433,400 字符与 615,111 字符的 prompt_tokens 都卡在 319,8xx」
// 的上游静默截断（网关完全无感知，因为 HTTP 200 且 prompt_tokens > 0）。
//
// 影响面：配置了 model_aliases 的 10 个源，其中 30 个模型行的窗口配置失效。
//
// ## 修复方式
//
// 查 model_meta 之前先把别名归一成真名。SourceRequestModelName 已实现该语义
// （真名优先 → 别名反查 → 都没有则原值返回），这里直接复用它，不另写一套。
//
// 对没配别名表的源（绝大多数），SourceRequestModelName 原值返回，
// 行为与引入本层之前**逐字节一致**。
package app

// ModelCapIntFor 别名感知的模型能力读取
//
// 与 ModelCapInt 的唯一区别：先用 src 的别名表把 model 归一成源内真名。
//
// src 需带该源的 model_aliases 与 models 列（请求链路上的 src 都带；
// 探测路径传入的 src 同样来自 api_sources 查询，也带）。
//
// 拿不到别名表时原值返回，因此对未配置别名的源零影响。
func (a *App) ModelCapIntFor(src map[string]any, model, column string) *int {
	return a.ModelCapInt(intOf(src, "id"), SourceRequestModelName(src, model), column)
}
