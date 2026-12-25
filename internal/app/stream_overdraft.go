// 流式透支掐断：余额耗尽后还能输出多少、以及到点怎么收尾。
// 限制器只在请求开始时余额 ≤ 0 挂载，按字符数换算输出上限（复用 EstTokensText 与 BillingPrice），
// 超限按协议正常收尾；余额下限 MaxNegativeBalanceYuan 是漏挂兜底。
// qoder/gemini-cli/doubao/anthropic 私有流经 private_stream_guard.go 统一 sink 应用本限制器。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"math"
	"strings"
)

// MaxNegativeBalanceYuan 余额允许透支的上限（元）：不能是 0（流中已发内容仍要计费），
// 0.5 约合十几万字符输出，够一轮正常收尾又不至于被当免费额度刷；仅流式请求生效，非流式钳 0。
const MaxNegativeBalanceYuan = 0.5

// overdraftFinishReason 透支断流写进日志的 finish_reason
//
// 与发给客户端的 "length" 刻意不同，理由同 repetitionFinishReason：
// 日志要能区分「模型真到长度上限」和「被网关因余额掐断」，
// 否则统计截断率时两类事件会混成一团，永远查不出是哪边变多了。
const overdraftFinishReason = "overdraft"

// outputTokensPerChar 输出文本「每字符 token 数」上界：取中文实测档（0.6）保守换算，
// 同一金额换算出更小字符上限。
//
// 系数唯一来源是估算器：有校准系数（TokenizerRatio）时取 1/ratio，
// 否则用 EstTokensText 对中文样本实测，不手工写魔数——默认结果与旧实现一致（0.6）。
func outputTokensPerChar() float64 {
	if r := TokenizerRatio(""); r != nil && *r > 0 {
		return 1 / *r
	}
	const sample = 1000
	text := strings.Repeat("中", sample)
	return float64(EstTokensText(text, nil)) / float64(sample)
}

// StreamCharLimit 按输出单价算出「允许透支金额能买多少输出字符」
//
// 返回 0 表示算不出来（单价缺失或为 0），调用方应视作「不挂限制器」：
// 没有费率时 BillingCharge 本来就收不到钱，限制输出毫无意义。
func StreamCharLimit(outPricePerMillion float64) int {
	perToken := outPricePerMillion / float64(BillingTokensPerUnit)
	perChar := outputTokensPerChar()
	if perToken <= 0 || perChar <= 0 {
		return 0
	}
	return int(math.Floor(MaxNegativeBalanceYuan / perToken / perChar))
}

// StreamGuard 流式输出字符数限制器
//
// 非并发安全：一个流式请求一个实例（与 RepetitionDetector 同一口径）。
type StreamGuard struct {
	limit int
	used  int
	fired bool
}

// NewStreamGuard 按余额与费率构造限制器；返回 nil 表示无需挂载
//
// 余额 > 0 是绝大多数请求：这里直接返回 nil，管道里每次判空即跳过，
// 不解析、不计数、不分配——「余额充足时行为完全不变」靠的就是这一条。
func NewStreamGuard(balanceYuan float64, price *PriceRule) *StreamGuard {
	if balanceYuan > 0 || price == nil {
		return nil
	}
	limit := StreamCharLimit(price.Output)
	if limit <= 0 {
		return nil
	}
	return &StreamGuard{limit: limit}
}

// Limit 本次挂载的字符上限（供日志与测试观察）
func (g *StreamGuard) Limit() int { return g.limit }

// Used 已累计的输出字符数
func (g *StreamGuard) Used() int { return g.used }

// Fired 是否已判定超限
func (g *StreamGuard) Fired() bool { return g.fired }

// Feed 统计一帧输出；返回 true 表示已超限，调用方必须立刻收尾并停止转发
//
// 只数**正文与思维链**的增量，不数 SSE 信封：信封每帧固定百来字节，
// 按信封长度计费会把限额算小一个数量级，用户会在远不到 0.5 元时被掐断。
// 思维链同样计入——它按输出 token 计价，跳过它等于把成本转嫁给平台。
func (g *StreamGuard) Feed(chunk string) bool {
	if g.fired {
		return true
	}
	if chunk == "" {
		return false
	}
	content, reasoning := StreamDelta(chunk)
	g.used += runeCount(content) + runeCount(reasoning)
	if g.used >= g.limit {
		g.fired = true
		return true
	}
	return false
}

// StreamOverdraftGuard 数据面入口：按余额与本次模型输出单价造限制器
//
// 余额取自密钥缓存里的用户行（与 BillingGate 同一份数据），不额外查库：
// 请求路径上多一次 SQL 换来的只是「更实时」的余额，而实时性缺口由
// MaxNegativeBalanceYuan 兜底（见文件头）。
func (a *App) StreamOverdraftGuard(c *Client, sourceID int, model string) *StreamGuard {
	if c == nil || BillingUserID(c) <= 0 {
		return nil
	}
	if floatOf(c.User, "balance") > 0 {
		return nil
	}
	return NewStreamGuard(floatOf(c.User, "balance"), a.BillingPrice(sourceID, model))
}

// OverdraftClientNote 给客户端看的透支断流说明
//
// 与 RepetitionClientNote 同一口径：说清「发生了什么、为什么、怎么办」。
// 用户只看到半截输出却没有任何提示，会以为是网络断了或者模型坏了。
// 不出现源名、密钥、上游真名，只提自己的钱包页——对外文案统一脱敏。
func OverdraftClientNote() string {
	return "\n\n[网关提示] 账户余额已耗尽：本次输出已达到透支上限（" +
		FmtMoney(MaxNegativeBalanceYuan, 2) + " 元），网关已中止本次生成。" +
		"已产生的部分费用会在钱包流水里结清，请充值后重试。"
}

// overdraftAbort 透支断流收尾序列：经 abortWithNote 统一生成说明帧 + finish_reason +
// [DONE]/转换器 Finish()，与复读熔断共用一份实现，避免协议收尾分叉。
func overdraftAbort(toClient clientStreamConv, meta *streamMeta, usage *Usage) string {
	return abortWithNote(toClient, meta, usage, OverdraftClientNote())
}
