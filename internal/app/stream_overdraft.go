// 流式透支掐断：余额耗尽后还能输出多少、以及到点怎么收尾。
//
// 需求见 docs/计费体系改造设计.md「3. 流式透支掐断」：
// 请求开始时余额 ≤ 0 由 BillingGate 直接拒绝（billing_part3.go），但
// **流式过程中**余额被并发请求扣光这件事，在请求开始那一刻看不见。
// 本文件负责这段窗口：按输出字符数挂一个限制器，超了就按协议正常收尾。
//
// ## 为什么用字符数而不是实时算钱
//
// 上游不在流式中间返回 usage（response_part2.go 里 out.Usage 只在收尾时
// 由转换器赋值，循环中无累计），循环里拿不到精确 token 数。用字符数当代理
// 指标，换算口径全部走既有事实来源：每字符 token 率取自 EstTokensText，
// 输出单价取自 BillingPrice —— 不新增任何「拍脑袋」的系数。
//
// ## 与余额下限（-0.5 元）的分工
//
// 限制器只在「请求开始时余额就 ≤ 0」时才挂，余额 > 0 的绝大多数请求零开销。
// 余额刚被并发请求扣到 0 时，密钥缓存（auth TTL 15s）里可能还是正数，
// 这一轮会漏挂限制器——兜底就是 billingApply 的 MaxNegativeBalanceYuan 下限。
// 两道闸一前一后：限制器管「正常情况少送内容」，下限管「漏挂时最多亏 0.5 元」，
// 缺任何一道都会留下无限透支的口子。
//
// ## 已知缺口
//
// 私有协议分支（pipeSpecialProto 的 qoder / gemini-cli / doubao）走各自的
// 转发函数，本限制器尚未接入；它们仍在余额下限的保护范围内。补挂时要按
// 各自的 write 点分别接 streamWriter.feed，不要图省事只改一个。
package app

import (
	"math"
	"strings"
)

// MaxNegativeBalanceYuan 余额允许透支的上限（元）
//
// 为什么是 0.5 而不是 0 或 1：
//   - 不能是 0：流式请求的钱是**结束后**才扣的，余额在流中被并发请求扣光时，
//     本次已发出的内容仍然要计费，钳 0 等于让这笔消费凭空消失；
//   - 0.5 是一个请求级别的小额兜底：按常见费率约合十几万字符输出，
//     足够让「余额刚好耗尽」的那一轮正常收尾，又不至于被当成免费额度刷；
//   - 不能更大：透支是**没有抵押**的信用，金额越大越接近「开了后门」。
//
// 只有流式请求（billingApply 的 allowNegative=true）能用到这个下限；
// 非流式请求钳 0，否则等于对所有调用方式开放透支。
const MaxNegativeBalanceYuan = 0.5

// overdraftFinishReason 透支断流写进日志的 finish_reason
//
// 与发给客户端的 "length" 刻意不同，理由同 repetitionFinishReason：
// 日志要能区分「模型真到长度上限」和「被网关因余额掐断」，
// 否则统计截断率时两类事件会混成一团，永远查不出是哪边变多了。
const overdraftFinishReason = "overdraft"

// outputTokensPerChar 输出文本的「每字符 token 数」上界
//
// 不自己拍数：用 EstTokensText 对一段纯中文样本实测。取中文（0.6 token/字）
// 而不是英文（0.25）是**故意的保守方向**——输出既可能是中文也可能是英文，
// 按最高的那一档算，同样的钱换算出更小的字符上限。最坏情况只会「早一点
// 掐断」，不会「多送内容」。将来 EstTokensText 的系数校准变了，这里跟着变，
// 不需要再手工同步一个魔数。
func outputTokensPerChar() float64 {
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
	// thinkLimit 思考额度（估算 token），0 表示不限制；thinkUsed 按推理增量累计
	thinkLimit int
	thinkChars int
	thinkBytes int
	thinkFired bool
}

// WithThinkBudget 挂上思考额度限制；限额 <= 0 时原样返回。
// 余额充足时 guard 原本为 nil，这里按需创建，供流式推理计数使用。
func (g *StreamGuard) WithThinkBudget(limit int) *StreamGuard {
	if limit <= 0 {
		return g
	}
	if g == nil {
		g = &StreamGuard{}
	}
	g.thinkLimit = limit
	return g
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

// ThinkFired 是否因思考额度到顶而触发
func (g *StreamGuard) ThinkFired() bool { return g.thinkFired }

// Feed 统计一帧输出；返回 true 表示已超限，调用方必须立刻收尾并停止转发
//
// 只数**正文与思维链**的增量，不数 SSE 信封：信封每帧固定百来字节，
// 按信封长度计费会把限额算小一个数量级，用户会在远不到 0.5 元时被掐断。
// 思维链同样计入——它按输出 token 计价，跳过它等于把成本转嫁给平台。
func (g *StreamGuard) Feed(chunk string) bool {
	if g.fired || g.thinkFired {
		return true
	}
	if chunk == "" {
		return false
	}
	content, reasoning := StreamDelta(chunk)
	if g.thinkLimit > 0 && reasoning != "" {
		g.thinkChars += runeCount(reasoning)
		g.thinkBytes += len(reasoning)
		if tokensFrom(g.thinkChars, g.thinkBytes, nil) > g.thinkLimit {
			g.thinkFired = true
			return true
		}
	}
	if g.limit > 0 {
		g.used += runeCount(content) + runeCount(reasoning)
		if g.used >= g.limit {
			g.fired = true
			return true
		}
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

// overdraftAbort 透支断流时的收尾序列
//
// 直接断开连接会让客户端卡住或报错（与复读熔断同一个坑），必须发收尾帧：
// 说明帧 + finish_reason + [DONE]（chat）或转换器 Finish()（responses/anthropic）。
// 收尾序列本身由 abortWithNote 统一生成，与复读熔断共用一份实现——
// 两处各写一份的话，将来改协议收尾只改一处就会分叉。
func overdraftAbort(toClient clientStreamConv, meta *streamMeta, usage *Usage) string {
	return abortWithNote(toClient, meta, usage, OverdraftClientNote())
}
