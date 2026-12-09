// 输入上限的**实测**：真的往上发，探出上游到底能吃多少。
//
// ## 与 inputbudget_probe.go 的区别
//
// 那个是「反推 + 探测后落库」，会把结论乘 5% 安全系数再写进
// model_meta.input_budget_tokens，并受 inputProbeMaxSteps=8 限制。
// 本文件是**一次性测量工具**：不落库、不留余量，只回答一个问题——
//
//	这条渠道实际能接住多少输入？
//
// 供运维在怀疑「窗口配错了」时手工跑一次（maintenance probe-input）。
//
// ## 为什么必须看上游回报的 prompt_tokens，而不是我们发了多少
//
// buildProbeInputBody 按**字节**堆填充文本（中文 3 字节/字），所以
// 「发了多少字节」与「上游算成多少 token」之间隔着两层换算。
// 唯一可信的数是上游在 usage.prompt_tokens 里回报的那个值。
// 因此本工具每一步都记录实测 token，结论以它为准。
//
// ## 判定「接住」的三条（与 probeInputAtSize 同口径）
//
//	① HTTP 2xx
//	② 不是错误信封（Trae 的 4026 是 HTTP 200 里的业务码）
//	③ 上游报了 token 用量——超限时上游常返回 200 + usage 全零，
//	   只看状态码会把「没接住」当成「接住了」
package app

import (
	"context"
	"io"
	"log"
	"strings"
)

// InputCeilingStep 一次测量的单步结果
type InputCeilingStep struct {
	// Bytes 我们实际发出去的填充字节数
	Bytes int
	// PromptTokens 上游回报的输入 token（0 = 上游没报，视为没接住）
	PromptTokens int
	// HTTP 上游状态码
	HTTP int
	// OK 三条判定是否全部通过
	OK bool
	// Note 失败原因（成功时为空）
	Note string
}

// MeasureInputCeiling 实测某源的输入上限
//
// ladder 是递增的填充字节数序列，逐级发送直到失败。返回全部步骤与
// 「最大的成功 token 数」。不写库、不做任何持久化。
//
// 成本：每级一次真实上游请求（输出上限压到 1 token）。
// 调用方必须显式触发，绝不能放进请求路径或定时任务。
func (a *App) MeasureInputCeiling(sourceID int, model string, ladder []int) []InputCeilingStep {
	src := a.SourceByID(sourceID)
	if src == nil {
		return []InputCeilingStep{{Note: "源不存在或未启用"}}
	}
	if model == "" {
		// 默认取该源声明的第一个模型；空串会让 BuildRequest 直接报「缺少模型名」
		if ms := jsonStrings(strOf(src, "models")); len(ms) > 0 {
			model = ms[0]
		}
	}
	key := a.probeKey(src)
	if key == "" {
		return []InputCeilingStep{{Note: "该源没有可用密钥"}}
	}
	out := make([]InputCeilingStep, 0, len(ladder))
	for _, bytes := range ladder {
		step := a.measureOne(src, model, key, bytes)
		out = append(out, step)
		log.Printf("输入上限实测：源 %d 发 %d 字节 → HTTP %d，实测 %d token，OK=%v %s",
			sourceID, bytes, step.HTTP, step.PromptTokens, step.OK, step.Note)
		if !step.OK {
			break // 失败即停：再往上只会更失败，白烧额度
		}
	}
	return out
}

// measureOne 发一个指定字节规模的请求并判定是否接住
func (a *App) measureOne(src map[string]any, model, key string, bytes int) InputCeilingStep {
	step := InputCeilingStep{Bytes: bytes}
	body := buildProbeInputBody(model, bytes)
	// 探测路径本身不经过上下文预算（attempt 直接调 BuildRequest，
	// 不走 PrepareAttempt 的 CtxApply），Trae 的字符预算也因 body 里没有
	// 裁剪许可而取 0（见 CtxTrimAllowedFor 的兜底）。所以这里不需要
	// 额外标记「别裁」——多发一个私有键反而会漏进上游 payload。
	// 必须用**流式**调用：Trae 的上游恒为 SSE，且它把 usage 放在私有事件里
	// （不是 OpenAI 的 usage 字段）。非流式路径下 attempt 只拿到原始 SSE 文本，
	// promptTokensOfBody 按 OpenAI 形状解析必然得到 0，会把「接住了」误判成
	// 「没接住」。实测：3000 字节的非流式探测返回 HTTP 200 但实测 0 token，
	// 就是这个原因。
	at := a.attempt(context.Background(), src, map[string]any{"key_value": key}, key, body, true)
	if at == nil {
		step.Note = "尝试返回空（内部错误）"
		return step
	}
	step.HTTP = at.HTTP
	step.PromptTokens = a.probePromptTokens(src, at)
	switch {
	case !at.OK || at.HTTP < 200 || at.HTTP >= 300:
		step.Note = "HTTP 失败：" + truncErr(at.Error)
		return step
	case ResponseIsErrorEnvelope(string(at.Body), at.Error):
		step.Note = "上游错误信封（上下文超限等）"
		return step
	case step.PromptTokens <= 0:
		step.Note = "HTTP 200 但没报用量（上游没接住，即 zero_usage）"
		return step
	}
	step.OK = true
	return step
}

// probePromptTokens 从一次尝试里取上游回报的输入 token
//
// 两条路：
//   - 标准 OpenAI 形状（usage.prompt_tokens 在响应体里）
//   - 私有 SSE（Trae 等）：把流读完交给该协议的转换器，从它的 Usage() 取
//
// 为什么不能只用第一条：Trae 恒为 SSE 且 usage 在私有事件里，按 OpenAI
// 形状解析永远得 0（见 measureOne 的注释）。
func (a *App) probePromptTokens(src map[string]any, at *AttemptResult) int {
	if at == nil {
		return 0
	}
	if n := promptTokensOfBody(at.Body); n > 0 {
		return n
	}
	if at.StreamBody == nil {
		return 0
	}
	raw, err := io.ReadAll(io.LimitReader(at.StreamBody, 64<<20))
	at.StreamBody.Close()
	if err != nil || len(raw) == 0 {
		return 0
	}
	if strings.ToLower(strOf(src, "protocol")) != "trae" {
		// 其它协议：先把 SSE 聚合成标准 chat.completion 再取 usage
		if agg := AggregateChatSSE(string(raw), ""); agg != nil {
			return promptTokensOfBody(agg)
		}
		return 0
	}
	conv := NewTraeStreamConverter(strOf(src, "models"))
	for _, line := range strings.Split(string(raw), "\n") {
		conv.Feed(line)
	}
	conv.Finish()
	if u := conv.Usage(); u != nil {
		return u.Prompt
	}
	return 0
}

// truncErr 错误文案截断（日志/输出用，避免整段上游报错刷屏）
func truncErr(s string) string {
	const max = 120
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
