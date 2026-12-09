// 本文件由 modelmeta_write.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import "strings"

// AutoFillModelLength 用上游声明的长度信息写入 model_meta
//
// 2026-11-27 改为**覆盖写入**（需求：「即便是已经填了的，也要探测之后填进去」）。
//
// 原实现用 COALESCE 只填 NULL，理由是「手工值可能来自实测，比上游声明可信」。
// 实际后果是：列里一旦有值（历史默认值、早期误写入的值），上游后来声明了
// 正确值也不会更新，模型弹窗里永远是旧数字，只能逐个手改。
//
// 兜底策略调整为「手动可覆盖」：探测写入后管理员仍能在模型弹窗里改；
// 下次探测会再次覆盖，所以改完想固定下来需要停止对该源探测。
//
// 只覆盖探测到的**非零**值：0 表示上游没声明，写入会把已有值擦成 0。
func (a *App) AutoFillModelLength(sourceID int, modelID string, ctxLen, maxOut int) {
	if sourceID <= 0 || modelID == "" || (ctxLen <= 0 && maxOut <= 0) {
		return
	}
	// 确保行存在
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return
	}
	// 覆盖写入，只写探测到的非零值（见函数头注释）
	if ctxLen > 0 {
		a.DB.Exec(`UPDATE model_meta SET context_window = ?
		 WHERE source_id = ? AND model_id = ?`, ctxLen, sourceID, modelID)
	}
	if maxOut > 0 {
		a.DB.Exec(`UPDATE model_meta SET max_output_tokens = ?
		 WHERE source_id = ? AND model_id = ?`, maxOut, sourceID, modelID)
	}
	a.ModelMetaInvalidate()
}

// AutoFillModelLengthIfEmpty 只在 context_window 为空时用上游声明填一次
//
// 与 AutoFillModelLength（覆盖写入）的分工：
//
//	AutoFillModelLength        上游声明可信、且会随账号变化 → 覆盖
//	AutoFillModelLengthIfEmpty 声明值只是「参考上限」，实测值更准 → 只补空
//
// 后者用于 Trae：注册表给的 context_window_tokens 是账号理论额度（dev 档），
// 实测单次请求能吃 1M 而声明只有 20 万。若每分钟用声明值覆盖，手工填的
// 实测值撑不过一轮探针——2026-12-09 实测：填 1,048,576 后约 1 分钟被改回
// 200,000，且界面上看不出是谁改的。
func (a *App) AutoFillModelLengthIfEmpty(sourceID int, modelID string, ctxLen int) {
	if sourceID <= 0 || modelID == "" || ctxLen <= 0 {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id, context_window) VALUES (?, ?, ?)
		 ON DUPLICATE KEY UPDATE context_window = COALESCE(context_window, VALUES(context_window))`,
		sourceID, modelID, ctxLen); err != nil {
		return
	}
	a.ModelMetaInvalidate()
}

// AutoFillModelFlags 用上游声明自动填「工具调用」能力
//
// 只填 NULL（未配置），不覆盖手工值——与 AutoFillModelLength 同一原则。
// reasoning 属于思考形态，已有 ThinkCapability 体系负责，这里不重复写。
// AutoFillModelFlags 把探测到的能力标记写入 model_meta
//
// 2026-11-27 修正（用户需求：「模型是否支持图片这些也要探测后填进去」）：
//   - 原来只接收 tools/reasoning 两个参数，但 reasoning **收了却没用**，
//     vision 连参数都没有——探测明明读到了（ProbeResult.Caps.Vision），
//     却全部丢弃，导致「支持图片」永远靠手填。
//   - 传 true 时改为**直接覆盖**而非 COALESCE：库里的 0 多半是列默认值，
//     不是管理员判断过「不支持」，用 COALESCE 会把默认值当成有效值锁死。
//   - 传 false 时不动该列：上游没声明 ≠ 不支持，主动置 0 会误伤
//     （很多上游的 /models 根本不返回能力字段，只返回 id）。
func (a *App) AutoFillModelFlags(sourceID int, modelID string, tools, reasoning, vision bool) {
	if sourceID <= 0 || modelID == "" {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return
	}
	sets := make([]string, 0, 3)
	if tools {
		sets = append(sets, "supports_tools = 1")
	}
	if reasoning {
		sets = append(sets, "supports_reasoning = 1")
	}
	if vision {
		sets = append(sets, "vision = 1")
	}
	if len(sets) == 0 {
		return
	}
	a.DB.Exec(
		`UPDATE model_meta SET `+strings.Join(sets, ", ")+`
		 WHERE source_id = ? AND model_id = ?`, sourceID, modelID)
	a.ModelMetaInvalidate()
}
