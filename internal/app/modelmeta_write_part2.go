// 本文件由 modelmeta_write.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// AutoFillModelLength 用上游声明的长度信息自动填充 model_meta
//
// 只在「库里还没有值」时写（NULL），绝不覆盖管理员手工填过的值——
// 手工值可能来自实测（如上游声明 128k、实际只收 32k），声明值不可信。
//
// 这是「自动识别上游」的落地点：探测 /models 拿到声明后调用，
// 管理员打开弹窗就能看到已填好的上下文窗口，无需手工录入。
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
	// 只在字段为 NULL 时填：NULL 表示「从未配置」，
	// 用 COALESCE 让已有值优先（COALESCE 返回第一个非 NULL）
	var c, m any
	if ctxLen > 0 {
		c = ctxLen
	}
	if maxOut > 0 {
		m = maxOut
	}
	a.DB.Exec(
		`UPDATE model_meta SET
		    context_window    = COALESCE(context_window, ?),
		    max_output_tokens = COALESCE(max_output_tokens, ?)
		 WHERE source_id = ? AND model_id = ?`, c, m, sourceID, modelID)
	a.l1.del("model_meta_all")
}

// AutoFillModelFlags 用上游声明自动填「工具调用」能力
//
// 只填 NULL（未配置），不覆盖手工值——与 AutoFillModelLength 同一原则。
// reasoning 属于思考形态，已有 ThinkCapability 体系负责，这里不重复写。
func (a *App) AutoFillModelFlags(sourceID int, modelID string, tools, reasoning bool) {
	if sourceID <= 0 || modelID == "" {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return
	}
	if tools {
		a.DB.Exec(
			`UPDATE model_meta SET supports_tools = COALESCE(supports_tools, 1)
			 WHERE source_id = ? AND model_id = ?`, sourceID, modelID)
		a.l1.del("model_meta_all")
	}
}
