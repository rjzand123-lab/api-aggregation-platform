// 对外错误码登记表：客户端看到的每一个 error.type 的唯一来源。
//
// ## 为什么要「登记制」
//
// 之前 apiErrorDocs（用户端错误码说明表）是手写的一份，而 clientAPIError
// 的调用点是另一份。两边必然漂移——实测就漂了：
//
//	文档写 404 model_not_found   实际返回 400 model_not_found
//	文档写 500 internal_error    实际返回 internal_server_error
//	文档写 403 model_not_allowed 全仓没有这个 type
//	文档写 504 upstream_timeout  全仓没有产生点
//
// 反过来 key_type_mismatch / thinking_not_supported / unsupported_parameter /
// invalid_tool_call_structure / context_budget_exceeded / not_found 这些
// **真实会返回**的 type 表里一个都没有，用户按文档排查必然扑空。
//
// 现在两边都从 errCodeTable 取：改一处即两边同步。
//
// 维护约束（改这张表前必读）：
//  1. 只登记**有真实产生点**的 type。改造前 504 upstream_timeout 写在文档里
//     却全仓没有产生点，用户按文档排查永远等不到它——表本身在骗人。
//  2. 新增 clientAPIError 调用点必须同时登记，否则文档里查不到。
//  3. 同一个 type 不能挂两个不同状态码，也不能用同一 type 表达两种不同
//     的处理动作（例：本地 JSON 解析失败与「上游不认字段」必须分开）。
//
// ## error.type 与 HTTP 状态码必须语义一致
//
// 客户端 SDK 多数按 error.type 决定是否退避重试：
//
//	· 429 配 type=upstream_error → 该退避的不退避，立刻重试把上游再打一遍
//	· 502 配 type=rate_limit_exceeded → 该换模型的去死等
//
// 因此 type 一律由 statusCode 派生（errorTypeForStatus），
// 只在有更精确的语义时才由调用方显式指定。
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
		"本次请求来自 dsh 客户端，但没有携带会话标识，无法把「同一段对话」固定在同一把上游密钥上。" +
			"请任选其一：① 在客户端请求头里加 X-Session-Id（值自选，同一段对话保持不变）；" +
			"② 按「接入指南 → 会话粘性」安装一行命令的小插件；" +
			"③ 到「密钥」页把该密钥的「接受随机分配账号」打开，接受同对话可能在多账号间切换"},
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
	{403, app.CodeUpstreamVerifying,
		"上游账号需要先完成验证（实名/人机验证/激活）才能调用。请联系管理员到对应渠道面板完成验证后重试"},
	{404, "not_found",
		"接口路径不存在。请核对请求地址：聊天为 /v1/chat/completions，Responses 为 /v1/responses，Anthropic 为 /v1/messages"},
	{429, "rate_limit_exceeded",
		"已达今日请求上限，或上游限流。请按响应头 Retry-After 的秒数退避后重试（不要立刻重试，否则会持续命中限流）"},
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

// errDocHint 按 error.type 查登记表里的「含义 + 怎么做」文案
//
// 用于上游 2xx + 业务错误信封的情形：此时 HTTP 状态码是 200，
// publicFailMessage 只能按 502 兜底说「服务暂时不可用，请稍后重试」——
// 而真实原因是「上下文超限，该缩短输入」。用登记表文案能直接指对方向。
//
// 返回空串表示该 type 未登记（调用方回落到原有文案，不要凭空编造）。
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

// upstreamFailType 上游失败时的 error.type
//
// 顺序：上游归一码（最精确）→ 状态码派生。
//
// 为什么不能一律 upstream_error（改造前的做法）：上游回 429 时
// 就变成「HTTP 429 + type=upstream_error」这种自相矛盾的组合，
// SDK 按 type 判断时不会退避（详见 chat_part4.go 的 cooldownErrType 注释，
// 那里已经为选源路径修过同一个问题，失败路径此前漏了）。
func upstreamFailType(code int, norm string) string {
	if norm != "" {
		return norm
	}
	return errorTypeForStatus(code)
}
