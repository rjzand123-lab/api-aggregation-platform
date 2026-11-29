// 质量诊断列清单与「字段分类」（从 quality.go 拆出：原文件加分类逻辑后超 200 行）。
package app

// QualityColumns 允许落库的诊断列白名单
//
// 任何不在表内的键一律丢弃，防止拼错列名导致 INSERT 失败。
func QualityColumns() []string {
	return []string{
		"upstream_model", "messages_count", "tools_count", "tool_calls_count",
		"prompt_chars_sent", "trim_applied", "trimmed_messages_count", "attempt_count",
		"finish_reason", "protocol_in", "protocol_out", "model_identity_changed",
		"identity_change_reason", "parameter_profile", "reasoning_content_stripped",
		"protocol_findings", "response_state",
	}
}

// QualityFeatureDrivenColumns 由「功能开关」驱动写入的诊断列
//
// 分类依据（逐个核对写入点得出，不是猜的）：
//
//	response_state             applyResponseState 里先判 response_integrity=1 才判定（httpsrv/chat_part4.go）
//	protocol_findings          协议结构校验结果（protocol_validate，httpsrv/chat_prepare.go）
//	model_identity_changed     ModelIdentityRecordChange（model_identity_guard，app/model_identity.go）
//	identity_change_reason     同上
//	parameter_profile          chatFillDiagnostics 参数档案（param_guard / 思考语义翻译，httpsrv/chat_prepare.go）
//	trim_applied               CtxApply 上下文裁剪（context_guard_mode，app/contexttrim.go）
//	trimmed_messages_count     同上
//	reasoning_content_stripped UpstreamNormalizeOpenAIBody 剥 reasoning_content（app/upstream_part2.go）
//
// 补充：trim_applied / trimmed_messages_count 目前由 qualityMeta（见
// httpsrv/chat_prepare.go 的 buildQualityMeta）直接写日志列，reasoning_content_stripped
// 目前只累加 App.qualityStrippedCount，三者都不经诊断袋。它们仍列在这里，
// 一是语义上确实由功能开关驱动，二是避免将来改由诊断袋写入时被纯日志开关挡住。
//
// 为什么必须单独分类：这些列的意义是「功能开了就得能看到它做了什么」。
// 若一并被 quality_log_fields 挡住，管理员打开 response_integrity=1 却永远
// 看不到 response_state，功能开关被另一个纯日志开关静默废掉。
//
// 其余列（messages_count / tools_count / tool_calls_count / prompt_chars_sent /
// attempt_count / finish_reason / protocol_in / protocol_out / upstream_model）
// 属于**纯统计**：只描述本次请求的规模与结果，与任何功能开关无关，
// 继续受 quality_log_fields 约束——关掉即不采集，以控制日志体积。
func QualityFeatureDrivenColumns() []string {
	return []string{
		"response_state", "protocol_findings",
		"model_identity_changed", "identity_change_reason",
		"parameter_profile", "trim_applied", "trimmed_messages_count",
		"reasoning_content_stripped",
	}
}

// QualityFeatureDriven 该列是否属于「功能开关驱动」类（不受 quality_log_fields 约束）
func QualityFeatureDriven(col string) bool {
	for _, c := range QualityFeatureDrivenColumns() {
		if c == col {
			return true
		}
	}
	return false
}
