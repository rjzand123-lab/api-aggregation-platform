// Token 估算与上下文预算（模块 A）。
//
// 为什么不引 tokenizer：请求路径上跑远端/本地 BPE 分词器，30 万字符量级要几十到
// 几百毫秒，与本项目「管理开销 < 5ms」的红线冲突；且各上游 tokenizer 不同、无法统一。
//
// L1 算法（O(n)，不做逐字符循环）：
//   CJK 字符约 1 token/字，ASCII 约 4 字符/token。
//   用 UTF-8 长度差反推 CJK 字数：cjk ≈ (bytes - chars) / 2
//   （CJK 占 3 字节算 1 字符，比 ASCII 多 2 字节；2 字节拉丁文会略微高估，
//   属可接受的保守方向——宁可高估占用，也不要低估后把请求撑爆上游。）
//
// 有源级校准系数（api_sources.token_chars_ratio，字符/token）时优先用它，
// 该值由历史 request_logs.prompt_chars / prompt_tokens 回归得出。
package app

import (
	"math"
)

// TokenMsgOverhead 每条消息的固定结构开销（role/分隔符等）
const TokenMsgOverhead = 4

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
const (
	CtxTransparent = 0 // 透明：只算预算、超限只记录告警，不裁剪
	CtxBalanced    = 1 // 平衡：预算内原样传递；超预算按完整轮次从旧到新裁剪
	CtxProtect     = 2 // 保护：先用更严格的模型级预算（窗口的 60%），其余同平衡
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
	return int(math.Ceil(float64(cjk)*1.0 + float64(chars-cjk)*0.25))
}

// EstTokensMessage 估算一条消息的 token 数（content + tool_calls + 结构开销）
func EstTokensMessage(m any, ratio *float64) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	chars := messageChars(mm)
	return EstTokensText(stringsRepeat("x", chars), ratio) + TokenMsgOverhead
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

// ModelCapInt 读 model_meta 的整型能力列；不存在返回 nil（未知≠0）
func (a *App) ModelCapInt(sourceID int, model, column string) *int {
	// 白名单列名（防注入；列名不能参数化）
	switch column {
	case "context_window", "max_output_tokens", "input_budget_tokens", "context_mode",
		"supports_tools", "supports_parallel_tools", "supports_reasoning":
	default:
		return nil
	}
	// 未接数据库（安装向导阶段/单测）时按「能力未知」处理，
	// 不能让 nil DB 直接 panic——未知是合法状态，不是错误。
	if a.DB == nil {
		return nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+column+" FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1",
		sourceID, model)
	if err != nil || row == nil {
		return nil
	}
	v, ok := row[column]
	if !ok || v == nil {
		return nil
	}
	n := intOf(row, column)
	return &n
}

// CtxModeResolve 本次请求生效的上下文模式：模型级 → 源级 → 全局
func (a *App) CtxModeResolve(src map[string]any, model string) int {
	if m := a.ModelCapInt(intOf(src, "id"), model, "context_mode"); m != nil {
		if *m >= 0 && *m <= 2 {
			return *m
		}
	}
	if v, ok := src["context_mode"]; ok && v != nil {
		n := intOf(src, "context_mode")
		if n >= 0 && n <= 2 {
			return n
		}
	}
	global := a.SettingInt("context_guard_mode", 0)
	if global >= 0 && global <= 2 {
		return global
	}
	return CtxTransparent
}
