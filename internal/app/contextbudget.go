// Token 估算与上下文预算（模块 A）。
//
// 为什么不引 tokenizer：请求路径上跑远端/本地 BPE 分词器，30 万字符量级要几十到
// 几百毫秒，与本项目「管理开销 < 5ms」的红线冲突；且各上游 tokenizer 不同、无法统一。
//
// L1 算法（O(n)，不做逐字符循环）：
//   ASCII 约 4 字符/token，CJK 约 1.7 字符/token（即 0.6 token/字）。
//   用 UTF-8 长度差反推 CJK 字数：cjk ≈ (bytes - chars) / 2
//   （CJK 占 3 字节算 1 字符，比 ASCII 多 2 字节；2 字节拉丁文会略微高估。）
//
// **CJK 系数为什么是 0.6 而不是 1.0**（2026-11-28 按线上数据校准）：
// 早期按「中文 1 token/字」估算，方向保守但错得太多——线上实测
// （request_logs 65037，源 79 deepseek-flash）
//
//	prompt_chars = 494037，prompt_tokens = 214005  →  1.97 字符/token
//
// 即真实约 0.51 token/字，按 1.0 估算会**高估近一倍**。高估的后果不是安全，
// 而是把本来能跑通的请求误判为超限并拒绝——用户明明没超窗口却调不通。
// 取 0.6（约 1.67 字符/token）留了约 20% 余量，配合预算里的 5% 安全边际
// 与输出预留，整体仍是「略高估」的保守方向，但不会误杀。
//
// 有源级校准系数（api_sources.token_chars_ratio，字符/token）时优先用它，
// 该值由历史 request_logs.prompt_chars / prompt_tokens 回归得出。
package app

import (
	"math"
	"strings"
)

// TokenMsgOverhead 每条消息的固定结构开销（role/分隔符等）
const TokenMsgOverhead = 4

// TokenCJKPerChar CJK 字符的 token 系数（token/字）
//
// 0.6 ≈ 1.67 字符/token，依据是线上实测 1.97 字符/token 再留约 20% 余量。
// 详见文件头「CJK 系数为什么是 0.6」。
const TokenCJKPerChar = 0.6

// 上下文预算常量
const (
	// CtxSafetyMargin 安全边际：窗口的 5%
	CtxSafetyMargin = 0.05
	// CtxMaxOutputCap 输出预留的硬上限（与 max_tokens 三字段截断一致）
	CtxMaxOutputCap = 65536
	// CtxProtectRatio 保护模式的预算比例：窗口的 60%
	CtxProtectRatio = 0.6
	// CtxFallbackMaxOutput 输出上限的**通用兜底值**（探测不到时用它）
	//
	// 需求（2026-11-27）：「如果超过三次都没探测出来，就取数值最通用的那一种填进去」。
	//
	// 取 8192 而不是 65536：这是一个几乎所有模型都支持的最小公约数
	// （OpenAI 兼容接口的常见默认就是 4096~8192）。
	// 探测不到时我们**不知道上游能给多少**，此时请求越大越危险——
	// 上游要么截短回复（体感「回答变浅」），要么直接 400。
	// 宁可让用户明确多要一次，也不要默默发一个上游接不住的数字。
	CtxFallbackMaxOutput = 8192
	// CtxProbeMaxAttempts 输出上限的探测重试次数
	//
	// 需求：「一直探，直到探出来为止」，但同时给了上限「超过三次」。
	// 3 次是需求方明确给的数字，不要改。
	CtxProbeMaxAttempts = 3
)

// 上下文模式
//
// 自 2026-11-29 起，这三种模式**只决定「预算怎么算」**，
// 不决定「超限怎么处置」——超了是拒绝还是裁剪，只看 settings.context_trim_accept
// （判定入口 app.ctxTrimAllowed，见 contextaccept.go）。
const (
	CtxTransparent = 0 // 透明：预算 = 窗口 - 输出预留 - 5% 安全边际
	CtxBalanced    = 1 // 平衡：预算同透明（当前无额外收紧），超限处置同样看开关
	CtxProtect     = 2 // 保护：用更严格的预算（窗口的 60%），其余同平衡
)

// EstTokensText 估算一段文本的 token 数
//
// ratio：校准系数（字符/token），>0 时直接除，跳过字符构成估算。
func EstTokensText(text string, ratio *float64) int {
	if text == "" {
		return 0
	}
	chars := runeCount(text)
	if chars == 0 {
		return 0
	}
	if ratio != nil && *ratio > 0 {
		return int(math.Ceil(float64(chars) / *ratio))
	}
	bytes := len(text)
	// UTF-8 多字节额外字节数的一半 ≈ CJK 字符数
	cjk := int(math.Max(0, math.Min(float64(chars), float64(bytes-chars)/2)))
	return int(math.Ceil(float64(cjk)*TokenCJKPerChar + float64(chars-cjk)*0.25))
}

// EstTokensMessage 估算一条消息的 token 数（content + tool_calls + 结构开销）
//
// 关键修复（2026-11-28）：必须对**真实文本**估算，不能先量字符数再造一串
// ASCII 送进 EstTokensText。
//
// 历史缺陷：旧实现是 EstTokensText(stringsRepeat("x", messageChars(mm)))，
// 而 stringsRepeat 生成的全是 ASCII 'x'，于是 EstTokensText 里
// 「cjk ≈ (bytes-chars)/2」恒为 0 → 每条中文消息都按 0.25 token/字符算，
// 只有真实值的约 1/4。线上实测（源 79，request_logs 65037）：
//
//	prompt_chars = 494037，prompt_tokens = 214005  →  2.31 字符/token
//	旧估算：494037 × 0.25 ≈ 123509 token（低估 42%）
//
// 后果：上下文超限判定永远判不出来——明明超了上游窗口，估算值却远低于预算，
// 请求照样发出去，然后被上游 400（context_length_exceeded）。这正是
// 「超限默认拒绝」功能一开始失效的根因，必须连同修复。
func EstTokensMessage(m any, ratio *float64) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	return EstTokensText(messageText(mm), ratio) + TokenMsgOverhead
}

// messageText 取出消息里所有计入 token 的文本（保留真实字符构成）
//
// 与 messageChars 的区别：后者只数「字符个数」（供裁剪的字符预算用），
// 这里要拿原文，因为 token 数与 CJK/ASCII 构成强相关。
func messageText(mm map[string]any) string {
	var b strings.Builder
	if s, ok := mm["content"].(string); ok {
		b.WriteString(s)
	} else if arr, ok := mm["content"].([]any); ok {
		for _, part := range arr {
			if pm, ok := part.(map[string]any); ok {
				if t, ok := pm["text"].(string); ok {
					b.WriteString(t)
				}
			}
		}
	}
	if tcs, ok := mm["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			b.WriteString(strOf(tcm, "id"))
			if fn, ok := tcm["function"].(map[string]any); ok {
				b.WriteString(strOf(fn, "name"))
				b.WriteString(strOf(fn, "arguments"))
			}
		}
	}
	// reasoning_content：历史消息里的思考过程（DeepSeek/部分中转把上一轮
	// 思考随 assistant 消息回传）。它会计入上游上下文，若不计入估算会
	// 低估请求大小 → 误以为没超窗口 → 上游静默截断。（2026-12-02 补漏）
	if rc, ok := mm["reasoning_content"].(string); ok {
		b.WriteString(rc)
	}
	return b.String()
}

// EstTokensMessages 估算一组消息的总 token
func EstTokensMessages(msgs []any, ratio *float64) int {
	total := 0
	for _, m := range msgs {
		total += EstTokensMessage(m, ratio)
	}
	return total
}

// EstTokensTools 估算 tools 定义的 token（用 JSON 长度按 4 字符/token）
func EstTokensTools(tools any) int {
	if tools == nil {
		return 0
	}
	b, err := encodeJSON(tools)
	if err != nil {
		return 0
	}
	return int(math.Ceil(float64(len(b)) / 4.0))
}

// CtxBudget 预算计算结果
type CtxBudget struct {
	// Tokens messages 预算（nil 表示窗口未知 → 不可能安全裁剪，只能走透明模式）
	Tokens *int
	Window *int
	Reserve int
	Mode   int
}

