// 模块 D：模型参数与能力适配（分级记录 + 可选拒绝）
//
// 对应 PHP common/param-profile.php。
//
// 现状：网关对参数的策略是「按上游能力 unset」，但没有分级、没有记录，
// 事后无法回答「这次请求到底被改了哪些参数」。本模块补齐分级与档案：
//
//	P0 透传 / P1 安全转换 / P2 安全忽略 / P3 必须拒绝 / P4 需实测（能力未知，按 P0 透传）
//
// 默认行为（param_guard=0）：保留现有策略，只把分级结果写成档案串落到
// request_logs.parameter_profile，例如 `think:1,maxtok:65536,tools:keep`。
//
// 开关置 1：命中 P3（不支持且忽略会改变任务意图）时 400 拒绝并说明原因，
// 而不是静默删掉参数。
//
// 能力未知的模型：三态列 NULL 一律按 P4 透传，绝不自行推断。
package app

import (
	"strconv"
	"strings"
)

// 参数等级常量
const (
	ParamP0Passthrough = "P0"
	ParamP1Convert     = "P1"
	ParamP2Ignore      = "P2"
	ParamP3Reject      = "P3"
	ParamP4Unknown     = "P4"
)

// ParamProfile 生成参数档案摘要
//
// 档案格式固定为 `k:v` 逗号分隔，便于后台按字符串搜索：
//
//	think     1=请求发往上游带了 thinking / 0=没有
//	thinkmode 模型+源共同决定的模式（0 自动 / 1 总是 / 2 从不）
//	maxtok    实际生效的最大输出 token（三种字段名归一后的值）
//	tools     keep=保留 / drop=被摘掉 / none=本来没有
//	effort    reasoning_effort 现值（无则省略）
//	rf        response_format 的 type（无则省略）
//	tc        tool_choice 是否透传
//
// upstreamBody 是实际发往上游的请求体（已按源适配过）。
//
// **重要语义边界（2026-11-27 补充说明）**：本函数看到的是**归一成 OpenAI chat
// 形状**的请求体，而私有协议的源（如 trae / qoder）在真正发出前还会再做一次
// 格式转换——转换后上游收到的是它自己的私有字段（Trae 是
// custom_model/function/messages 那套，根本没有 max_tokens / thinking）。
//
// 因此本档案回答的是「**我们打算向上游请求什么参数**」，不是「上游最终收到的
// 字段名」。排查时的正确读法：
//
//	maxtok:8192 + protocol_out:trae → 我们请求了 8192 输出上限，由 Trae 转换层
//	                                   按自己的口径承载（不会出现 max_tokens 字段）
//	think:1                        → 我们带上了思考意图，转换层会翻成私有语义
//
// 曾经踩过的误判：看到档案里 maxtok:8192 就以为载荷里应该有 max_tokens，
// 查不到便认定「档案在编造」。实际是转换层吃掉了这个字段——档案本身没错，
// 错在没人说明这两层的关系。要确认上游真实收到的参数，看 payload 文件里的
// request_body（那才是最终发出的字节）。
func ParamProfile(upstreamBody map[string]any, thinkMode int) string {
	parts := make([]string, 0, 7)
	if _, ok := upstreamBody["thinking"]; ok {
		parts = append(parts, "think:1")
	} else {
		parts = append(parts, "think:0")
	}
	parts = append(parts, "thinkmode:"+Itoa(thinkMode))

	// 最大输出：三种字段名同时存在时取最大值
	maxTok := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := upstreamBody[f]; ok && v != nil {
			if n, ok := toIntStrict(v); ok && n > maxTok {
				maxTok = n
			}
		}
	}
	if maxTok > 0 {
		parts = append(parts, "maxtok:"+Itoa(maxTok))
	}

	if tools, ok := upstreamBody["tools"].([]any); ok {
		if len(tools) > 0 {
			parts = append(parts, "tools:keep")
		} else {
			parts = append(parts, "tools:keep0")
		}
	} else {
		parts = append(parts, "tools:none")
	}

	if v, ok := upstreamBody["reasoning_effort"]; ok && v != nil {
		if s, ok := v.(string); ok && s != "" {
			parts = append(parts, "effort:"+TruncRunes(s, 16))
		}
	}
	if rf, ok := upstreamBody["response_format"].(map[string]any); ok {
		if t := strOf(rf, "type"); t != "" {
			parts = append(parts, "rf:"+TruncRunes(t, 16))
		}
	}
	if _, ok := upstreamBody["tool_choice"]; ok {
		parts = append(parts, "tc:1")
	}

	// 采样与生成参数（2026-12-15）：不开请求落盘时，这里是看这些值的唯一出处。
	// 只记「客户端确实给了」的字段，没给的省略——不写默认值，否则每行都一样长、
	// 反而看不出差异。
	parts = appendFloat(parts, "temp", upstreamBody["temperature"])
	parts = appendFloat(parts, "topp", upstreamBody["top_p"])
	parts = appendFloat(parts, "pres", upstreamBody["presence_penalty"])
	parts = appendFloat(parts, "freq", upstreamBody["frequency_penalty"])
	parts = appendFloat(parts, "tempf", upstreamBody["top_k"])
	if v, ok := upstreamBody["seed"]; ok && v != nil {
		if n, ok := toIntStrict(v); ok {
			parts = append(parts, "seed:"+Itoa(n))
		}
	}
	if n, ok := toIntStrict(upstreamBody["n"]); ok && n > 1 {
		parts = append(parts, "n:"+Itoa(n))
	}
	if v, ok := upstreamBody["stream"].(bool); ok && v {
		parts = append(parts, "stream:1")
	}
	if v, ok := upstreamBody["stop"]; ok && v != nil {
		parts = append(parts, "stop:1")
	}
	return TruncRunes(strings.Join(parts, ","), 191)
}

// appendFloat 把客户端显式给出的浮点参数写成 k:v
//
// 只认数字类型：字符串/布尔/对象都不是采样参数的形状，忽略而不是写进去，
// 否则档案里会出现 temp:null 这类没有判断价值的条目。
func appendFloat(parts []string, key string, v any) []string {
	if v == nil {
		return parts
	}
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	default:
		return parts
	}
	// %g 去掉多余的小数 0：0.7 不写成 0.700000，1.0 写成 1
	return append(parts, key+":"+strconv.FormatFloat(f, 'g', 6, 64))
}

// ParamGuardRejectReason P3 拒绝判定
//
// 只在 param_guard=1 且模型能力**明确为不支持**时才拒绝。
//
// 当前纳入 P3 的参数只有一类：客户端显式要求工具调用（tools 非空）而该模型
// model_meta.supports_tools = 0。理由：静默摘掉 tools 会让模型改用纯文本回答，
// 直接改变任务形态（客户端的 agent 循环会空转），属于「忽略会改变任务意图」。
//
// 能力为 NULL（未知）按 P4 透传，不在此拒绝。
//
// 返回拒绝原因；空串=不拒绝。
func (a *App) ParamGuardRejectReason(body, source map[string]any, model string) string {
	if !a.QualityFlag("param_guard") {
		return ""
	}
	tools, ok := body["tools"].([]any)
	if !ok || len(tools) == 0 {
		return ""
	}
	// 别名感知：能力列按真名录入，model 可能是别名（见 modelcap_for.go）
	supports := a.ModelCapIntFor(source, model, "supports_tools")
	if supports == nil || *supports != 0 {
		return "" // 1=支持 或 nil=未知（按 P4 透传），都不拒绝
	}
	return "模型 \"" + model + "\" 不支持工具调用（tools），无法完成本次任务；" +
		"请移除 tools 后重发，或改用支持工具调用的模型"
}
