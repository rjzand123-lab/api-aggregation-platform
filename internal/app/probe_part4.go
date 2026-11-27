// 本文件由 probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// autoFillFromProbeResult 把探测到的能力字段统一写入 model_meta
//
// 只填 NULL（未配置），不覆盖管理员手工值——手工值常来自实测，
// 比上游声明更可信（上游声明 128k、实际只收 32k 的情况真实存在）。
func (a *App) autoFillFromProbeResult(src map[string]any, res ProbeResult) {
	sid := intOf(src, "id")
	if sid <= 0 || len(res.Caps) == 0 {
		return
	}
	for modelID, cap := range res.Caps {
		if modelID == "" {
			continue
		}
		if cap.ContextLength > 0 || cap.MaxOutputLength > 0 {
			a.AutoFillModelLength(sid, modelID, cap.ContextLength, cap.MaxOutputLength)
		}
		// 无条件调用：vision / reasoning 与 tools 是相互独立的维度。
		// 原来这里是 `if cap.Tools { AutoFillModelFlags(..., true, ...) }`，
		// 后果是「不支持工具调用但支持图片」的模型连 vision 都写不进去，
		// 而且 reasoning 参数当时根本没被使用。函数内部各自判断是否落库。
		a.AutoFillModelFlags(sid, modelID, cap.Tools, cap.Reasoning, cap.Vision)
	}
}
