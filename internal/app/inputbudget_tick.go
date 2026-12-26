// 输入预算的调度入口（从 scheduler.go 拆出，原文件超 200 行硬上限）。
//
// 与 field_probe_schedule.go 的分工：那个管「思考能力」探测的调度，
// 本文件管「输入预算」探测的调度。两者都遵循同一套节流原则
// （每轮最多一个源、按流量排序、探测之间留间隔）。
package app

import "log"

// maybeProbeInputBudget 补探「还没有输入预算」的模型
//
// 为什么需要独立的调度：
//
//	model_meta.input_budget_tokens 是「这个模型实际能吃多少输入 token」，
//	与标称的 context_window 是两回事（标称 26 万的模型实测只有 15 万）。
//	没有这个值时，预算模块只能按标称值判断，于是发出上游接不住的请求，
//	得到 200 + prompt_tokens=0 的静默失败。
//
// 顺序：先用历史日志反推（零成本），反推不出的才主动探测。
// 每轮最多探 1 个源，避免集中打上游触发限流。
func (s *workerTasks) maybeProbeInputBudget() {
	// ① 历史反推：一次扫描覆盖所有有流量的模型，代价只有一次 SQL
	if n := s.app.BackfillInputBudgets(30); n > 0 {
		log.Printf("输入预算回填：本轮写入 %d 个模型", n)
	}
	// ② 主动探测：只对反推不出结论的（新模型、低流量模型）
	if n := s.app.ProbeMissingInputBudgets(); n > 0 {
		log.Printf("输入预算补探：本轮探测 %d 个源", n)
	}
}
