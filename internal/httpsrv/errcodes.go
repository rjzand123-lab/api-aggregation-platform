// 对外错误码登记表：客户端看到的每一个 error.type 的唯一来源。
// 登记制约束：只登记有真实产生点的 type；新增 clientAPIError 调用点必须同时登记；
// 一个 type 不挂两个状态码，也不表达两种处理动作。type 默认由状态码派生，
// 仅在语义更精确时由调用方指定。详细决策记录已移入知识库与提交说明。
package httpsrv

import "aiapigo/internal/app"

// errCodeDoc 一条错误码登记项
type errCodeDoc struct {
	Code int    `json:"code"`
	Type string `json:"type"`
	// Msg 面向调用方的含义说明 + 该怎么做（必须可操作，不能只说「失败了」）
	Msg string `json:"msg"`
}

// errCodeTable 全部对外错误码（顺序即用户端展示顺序）
//
// 每一条都必须有真实产生点，禁止登记「将来可能用到」的码——
// 那正是之前 504 upstream_timeout 写进文档却从不出现的原因。
var errCodeTable = []errCodeDoc{
	{400, "invalid_request_error",
		"请求体不合法：JSON 解析失败、messages 为空，或缺少必填字段。请按 OpenAI 协议检查请求体结构"},
	{400, "model_not_found",
		"模型不存在或未在任何可用源上配置。请调用 /v1/models 获取当前可用的模型名，注意不要带多余前缀"},
	{400, app.CodeUpstreamParam,
		"上游不接受本次请求的参数（如某个思考/工具字段）。错误信息里会点名具体字段，按提示改字段或移除后重试；" +
			"若客户端无法改字段，请管理员在后台「密钥管理 → 字段兼容」把策略设为「转换 + 保底」"},
	{400, "thinking_not_supported",
		"当前渠道无法满足你的思考开关设置（例如你要求关闭思考，但该渠道不支持关闭）。" +
			"请改用支持该能力的模型，或请管理员开启「字段兼容 → 转换 + 保底」"},
	{400, "unsupported_parameter",
		"请求里带了该渠道无法表达的参数，已被网关拒绝。请移除该参数，或请管理员开启「字段兼容 → 转换 + 保底」"},
	{400, "invalid_tool_call_structure",
		"工具调用的消息结构不合法（如 assistant 的 tool_calls 与后续 tool 消息不配对）。请检查对话历史中的工具调用与结果是否成对"},
	{400, app.CodeUpstreamContext,
		"请求上下文超过模型可用输入上限。错误信息里会给出估算 token 数、上限与窗口大小；" +
			"请缩短对话历史或减少粘贴内容，或改用上下文窗口更大的模型"},
	{400, app.CodeDSHSessionRequired,
		"本次请求来自 dsh 客户端，但平台未接收到会话 ID：可能是客户端未发送，或发送的会话 ID 不在平台支持的字段里。" +
			"支持的会话头：X-Session-Id、X-Conversation-Id、X-Chat-Id、X-Claude-Code-Session-Id、X-Session-Affinity、" +
			"Session-Id、X-Aiapigo-Session-Id、X-Gateway-Session-Id、X-Thread-Id；" +
			"支持的请求体字段：session_id、session-id、conversation_id、thread_id、chat_id、conversation.id、" +
			"Anthropic metadata.session_id / metadata.user_id 会话段、previous_response_id。" +
			"无法把「同一段对话」固定在同一把上游密钥上，请任选其一：" +
			"① 在客户端请求头里加 X-Session-Id（值自选，同一段对话保持不变）；" +
			"② 按「接入指南 → 会话粘性」安装一行命令的小插件；" +
			"③ 到「密钥」页把该密钥的「接受随机分配账号」打开，接受同对话可能在多账号间切换；" +
			"④ 在密钥设置开启「平台生成会话 ID」（客户端未传时由平台按首条消息+时间生成；" +
			"风险提示：每轮生成新会话 ID 可能导致会话串/绘画串，因为上游接续依赖会话 ID）"},
	{400, "context_budget_exceeded",
		"请求上下文超过该模型可用输入预算。请缩短对话历史，或请管理员在后台「系统设置 → 质量保障」开启「接受降智（超限自动裁剪）」"},
	{401, "invalid_api_key",
		"密钥无效、已被删除，或所属用户已被禁用。请检查 Authorization 头是否为 Bearer <key> 格式，或到「密钥」页确认该密钥仍启用"},
	{401, app.CodeUpstreamAuth,
		"上游拒绝了本渠道的凭据（不是你的密钥问题）。请稍后重试，或联系管理员检查渠道配置"},
	{402, "insufficient_user_quota",
		"账户余额不足。请到「钱包」页充值后再试，错误信息里会给出当前余额"},
	{403, "quota_exceeded",
		"本密钥累计消费已达封顶。请到「钱包」页查看，或联系管理员调整该密钥的消费上限"},
	{403, "key_type_mismatch",
		"该模型属于其他分类，你的密钥类型不可调用。请改用与密钥类型匹配的模型，或联系管理员调整密钥类型"},
	// 阶段 7 T7.5/T7.6：API Key 访问控制（IP 白/黑名单、模型/源权限）的 403。
	// 四个 type 与 app/keyaccess.go 的原因码一一对应，文案也与之同源。
	{403, app.KeyAccessIPBlocked,
		"该 API 密钥的 IP 黑名单命中当前来源地址，请求已被拒绝。请到「密钥」页检查该密钥的 IP 黑名单配置"},
	{403, app.KeyAccessIPNotAllowed,
		"当前来源地址不在该 API 密钥的 IP 白名单内，请求已被拒绝。请到「密钥」页把当前出口 IP 加入白名单，或改用不需要白名单的密钥"},
	{403, app.KeyAccessModelForbidden,
		"该 API 密钥未被授权调用此模型，请求已被拒绝（未发送给上游）。请到「密钥」页调整该密钥的可用模型，或换用密钥档位允许的模型"},
	{403, app.KeyAccessSourceForbidden,
		"该 API 密钥未被授权使用本次请求所需的 API 源，请求已被拒绝（未发送给上游）。请到「密钥」页调整该密钥的允许源、换用其它模型，或联系管理员"},
	{403, app.CodeUpstreamVerifying,
		"上游账号需要先完成验证（实名/人机验证/激活）才能调用。请联系管理员到对应渠道面板完成验证后重试"},
	{404, "not_found",
		"接口路径不存在。请核对请求地址：聊天为 /v1/chat/completions，Responses 为 /v1/responses，Anthropic 为 /v1/messages"},
	{413, "request_too_large",
		"请求体超过大小上限（已鉴权接口 8MB，匿名入口 64KB）。请缩短输入或减少附带文件后重试"},
	{429, "rate_limit_exceeded",
		"已达今日请求上限，或上游限流。请按响应头 Retry-After 的秒数退避后重试（不要立刻重试，否则会持续命中限流）"},
	// 阶段 7 T7.7/T7.8：并发上限与 TPM 的 429（与 rate_limit_exceeded 并列，
	// 让客户端能分清是「并发满了」「token 太快」还是「请求太频繁」）。
	{429, app.CodeConcurrencyLimit,
		"该 API 密钥的并发请求数已达上限（client_keys.max_concurrent）：本密钥同时只能处理这么多请求。" +
			"请等待已有请求（尤其流式响应）结束后再重试；如需更高并发请联系管理员调整该密钥的并发上限"},
	{429, app.CodeTPMLimit,
		"该 API 密钥每分钟 token 用量已达上限（client_keys.tpm_limit）。请等下一分钟窗口刷新后重试，" +
			"或联系管理员调高该密钥的 TPM 上限；同时可减少单次请求的输入输出长度"},
	{429, app.CodeUpstreamQuota,
		"上游渠道当日额度已用完，等待额度刷新后自动恢复。请稍后重试，或改用其它模型"},
	{429, app.CodeUpstreamQueue,
		"上游模型正在排队（渠道套餐容量紧张，请求未被拒绝也没被执行）。" +
			"请按响应头 Retry-After 的秒数退避后重试；若长时间持续出现请联系管理员扩容"},
	// 451 而不是 403（2026-12-09）：401/403 会被客户端当成「鉴权失败」翻译成
	// 「密钥无效」，正文文案整段丢失。451 落在「因政策原因不可用」这一类，
	// 不触发任何客户端的鉴权分支，它们只能显示我们写的话。
	{451, "api_suspended",
		"该账号的 API 权限已暂停（内容安全命中）：查模型、查余额仍可用，发消息会被拒绝。" +
			"请登录用户中心，在「工单」提交申诉，管理员核实后恢复"},
	{451, "content_blocked",
		"本次请求含平台禁止的内容，已被内容安全检测拦下，未发送给上游。" +
			"该账号的 API 权限已一并暂停，请登录用户中心，在「工单」提交申诉"},
	{500, "internal_server_error",
		"服务端内部错误。请稍后重试；若持续出现请联系管理员并附上请求时间"},
	{502, app.CodeUpstreamGeneric,
		"上游返回异常，网关已自动尝试其它源仍失败。请稍后重试；若持续出现请联系管理员"},
	{502, app.CodeUpstreamModel,
		"上游没有这个模型（渠道侧已下架或改名）。请调用 /v1/models 确认可用模型，或联系管理员修正源配置"},
	{501, "channel_protocol_unsupported",
		"该模型当前落在暂不支持响应侧协议转换的渠道（目前只有 Kiro）。网关已明确拒绝而不是返回空回复；" +
			"请改用其它模型，或请管理员在「反代渠道」页下线/替换该渠道"},
	{503, "no_source_available",
		"当前没有可用的 API 源（可能全部被禁用、冷却中或额度耗尽）。请稍后重试，或联系管理员检查源配置"},
	{504, app.CodeUpstreamTimeout,
		"上游响应超时。请稍后重试；长上下文请求更容易超时，可先缩短输入"},
}

// apiErrorDocs 用户端错误码说明表（由 errCodeTable 生成，杜绝漂移）
func apiErrorDocs() []map[string]any {
	out := make([]map[string]any, 0, len(errCodeTable))
	for _, d := range errCodeTable {
		out = append(out, map[string]any{
			"code": d.Code,
			"type": d.Type,
			"msg":  d.Msg,
		})
	}
	return out
}

// errDocHint 按 error.type 查登记表里的「含义 + 怎么做」文案；空串表示未登记。
func errDocHint(typ string) string {
	if typ == "" {
		return ""
	}
	for _, d := range errCodeTable {
		if d.Type == typ {
			return d.Msg
		}
	}
	return ""
}

// errorTypeForStatus 按 HTTP 状态码派生 error.type
//
// 用于「没有更精确语义」的场景（上游失败、panic 兜底等）。
// 优先级：调用方给的上游归一码 > 状态码派生。
func errorTypeForStatus(code int) string {
	switch {
	case code == 413:
		return "request_too_large"
	case code == 429:
		return "rate_limit_exceeded"
	case code == 402:
		return "insufficient_user_quota"
	case code == 401:
		return "invalid_api_key"
	case code == 503:
		return "no_source_available"
	case code == 504:
		return app.CodeUpstreamTimeout
	case code >= 500:
		return app.CodeUpstreamGeneric
	case code >= 400:
		return "invalid_request_error"
	}
	return app.CodeUpstreamGeneric
}

// upstreamFailType 上游失败时的 error.type：上游归一码（最精确）→ 状态码派生。
// 不能一律 upstream_error，避免「HTTP 429 + type=upstream_error」让 SDK 不按类型退避。
func upstreamFailType(code int, norm string) string {
	if norm != "" {
		return norm
	}
	return errorTypeForStatus(code)
}
