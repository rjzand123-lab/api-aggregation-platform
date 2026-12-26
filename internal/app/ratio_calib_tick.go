// 换算系数自动校准的调度入口（2026-12-09）。
//
// 与 inputbudget_tick.go 同一范式：那个每分钟反推「模型能吃多少 token」，
// 这里每分钟反推「字符怎么折成 token」。两者合起来才让上下文预算可信——
// 只有容量准、量尺也准，裁剪判定才不会误杀。
package app

import "log"

// maybeCalibrateRatio 从历史日志自动校准 api_sources.token_chars_ratio
//
// 每分钟跑一次，但真正写库很少：只有「样本够多、够稳定、且与现值差异 >20%」
// 才会写（边界见 ratio_calib.go 文件头）。所以它平时只是几毫秒的一次
// GROUP BY，不会把值改来改去。
func (s *workerTasks) maybeCalibrateRatio() {
	if n := s.app.CalibrateRatios(14); n > 0 {
		log.Printf("换算系数校准：本轮更新 %d 个源", n)
	}
}
