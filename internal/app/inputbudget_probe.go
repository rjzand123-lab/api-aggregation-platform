// 输入预算的**主动探测**：历史数据不足时，真的发请求找出可用上限。
//
// ## 为什么不复用现有探测
//
// 现有的 maxoutput_probe.go 探的是**输出**上限，做法是「发 max_tokens=1 的
// 极小请求，从成功响应里读上游回报的 max_output_tokens 字段」——零成本、
// 零风险，因为上限写在响应里。
//
// 输入上限没有这个便利：上游不会告诉你「你能发多少」，只能**试探到失败为止**。
// 所以本模块必须发真实的大请求，代价与风险都高，必须严格节流。
//
// ## 失败形态与判定
//
// 输入超限有两种失败形态，本模块都要能识别：
//
//	4026 错误信封      —— 正文带业务错误码（见 response_state.go）
//	200 + prompt_tokens=0 —— 表面成功但没报用量（见 zero_usage）
//
// 第二种最危险：如果只按 HTTP 状态判断，会把它当成功，于是「探测到了
// 一个大得离谱的上限」。所以判定必须同时看 usage。
//
// ## 节流
//
// 每次探测都是一次真实的上游调用（消耗账号额度）。实测同一源连续约 30 个
// 请求会被 429。因此：
//
//	· 每个 (源,模型) 一生只探一次（结论落库后不再探）
//	· 探测之间留 probeBackoff 间隔
//	· 二分次数有硬上限（inputProbeMaxSteps）
package app

import (
	"context"
	"encoding/json"
	"math"
)

const (
	// inputProbeMaxSteps 单次探测的最大二分步数
	//
	// 每步都是一次真实上游请求。8 步足以把 20 万到 100 万的区间收敛到
	// 约 3000 token 的精度（1000000/2^8），没必要更细。
	inputProbeMaxSteps = 8

	// inputProbeStartTokens 探测起点：从多大开始试
	//
	// 太小会浪费步数在「显然能成功」的区间（每步都是一次真实请求）；
	// 太大则第一步就失败，只能靠二分往下收敛，同样浪费。
	// 64000 是绝大多数模型的舒适区，作为起点能快速分出「小窗口/大窗口」。
	inputProbeStartTokens = 64000

	// inputProbeMaxTokens 探测上界（防止把窗口标成天文数字）
	inputProbeMaxTokens = 2_000_000
)

// inputProbeResult 一次探测的结论
type inputProbeResult struct {
	// Budget 可用输入上限（0 = 没探出来）
	Budget int
	// Steps 实际发了几次请求
	Steps int
	// Note 过程说明（写日志用）
	Note string
}

// probeInputBudgetOnce 对单个 (源,模型) 做一次二分探测
//
// 策略：从 start 开始，先确认能成功；成功后翻倍上涨直到失败或触顶，
// 再在 [lastOK, firstFail] 之间二分。
//
// 为什么「先翻倍再二分」而不是直接二分：窗口量级跨度大（3 万到 100 万），
// 直接二分的初始区间无法确定——下界不知道，上界只能猜。翻倍找边界是
// 对数级定位，和二分同阶但更简单。
func (a *App) probeInputBudgetOnce(src map[string]any, model string) inputProbeResult {
	sid := intOf(src, "id")
	res := inputProbeResult{}
	if sid <= 0 || model == "" {
		res.Note = "参数非法"
		return res
	}
	key := a.probeKey(src)
	if key == "" {
		res.Note = "无可用密钥"
		return res
	}

	lastOK := 0
	firstFail := 0
	cur := inputProbeStartTokens
	for step := 0; step < inputProbeMaxSteps; step++ {
		res.Steps++
		ok := a.probeInputAtSize(src, model, key, cur)
		if ok {
			lastOK = cur
			// 已到上界：不再涨，直接以当前值为结论
			if cur >= inputProbeMaxTokens {
				break
			}
			next := cur * 2
			if next > inputProbeMaxTokens {
				next = inputProbeMaxTokens
			}
			// 已经失败过 → 改为二分，不再翻倍
			if firstFail > 0 {
				next = (lastOK + firstFail) / 2
			}
			if next <= lastOK {
				break
			}
			cur = next
			continue
		}
		firstFail = cur
		if lastOK == 0 {
			// 起点就失败：往下减半继续找
			cur = cur / 2
			if cur < inputBudgetMinTokens {
				res.Note = "起点即失败且已降到下限，无法确定可用区间"
				return res
			}
			continue
		}
		// 有下界也有上界 → 二分
		next := (lastOK + firstFail) / 2
		if next <= lastOK || firstFail-next < 1000 {
			break // 区间已足够小
		}
		cur = next
	}
	if lastOK < inputBudgetMinTokens {
		res.Note = "可用上限过小，不写入"
		return res
	}
	// 与历史反推同一口径：留 5% 余量
	res.Budget = int(math.Floor(float64(lastOK) * inputBudgetSafetyRatio))
	res.Note = "探测成功"
	return res
}

// probeInputAtSize 发一个指定输入规模的请求，判断上游是否接住
//
// 判定「接住」必须同时满足：
//
//	① HTTP 2xx
//	② 不是错误信封（4026 等）
//	③ 上游报了 token 用量（prompt_tokens > 0）
//
// ③ 是关键：超限时上游常常返回 200 但 usage 全零（见 zero_usage），
// 只看状态码会把它当成功，于是探出一个虚高的上限。
func (a *App) probeInputAtSize(src map[string]any, model, key string, tokens int) bool {
	body := buildProbeInputBody(model, tokens)
	// ctx 必须是非 nil：attempt 会把它交给 context.WithTimeout，
	// 传 nil 直接 panic("cannot create context from nil parent")，
	// 而本函数跑在调度器 goroutine 里且无 recover → 整个进程被带走。
	at := a.attempt(context.Background(), src, map[string]any{"key_value": key}, key, body, false)
	if at == nil || !at.OK || at.HTTP < 200 || at.HTTP >= 300 {
		return false
	}
	if ResponseIsErrorEnvelope(string(at.Body), at.Error) {
		return false
	}
	// 必须有真实用量：零用量视为上游没接住（见 zero_usage）
	if promptTokensOfBody(at.Body) <= 0 {
		return false
	}
	return true
}

// promptTokensOfBody 从上游响应体里取 prompt_tokens（0 = 上游没报用量）
//
// 复用 ExtractUsageTokens 而不是自己解析：它已经兼容 OpenAI / DeepSeek /
// Anthropic 三种 usage 形状（见 response.go），自己写一套必然漏掉其中几种。
func promptTokensOfBody(body []byte) int {
	if len(body) == 0 {
		return 0
	}
	var j map[string]any
	if json.Unmarshal(body, &j) != nil {
		return 0
	}
	usage, ok := j["usage"]
	if !ok {
		return 0
	}
	return ExtractUsageTokens(usage).Prompt
}
