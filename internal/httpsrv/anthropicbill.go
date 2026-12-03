// Anthropic 端点（/v1/messages）成功路径的计费接线。
//
// 为什么单独成文件：chat_part3.go 已接近 200 行目标线，而「口径」这件事
// 值得集中一处说明——它必须与 chat 端点逐字一致，任何分叉都是账目对不上。
package httpsrv

import "aiapigo/internal/app"

// anthropicBill 成功路径的「写日志 + 扣费」出口
//
// 生产实现直接复用 chat 端点的 finishLog，而不是自己调 BillingCharge：
// 只有同一个函数才能保证 billModel（源内真实模型名 + 别名回落）、keyID
// （贡献者折扣）、stream（流式才允许透支）这三项口径不分叉。
//
// 抽成变量是为了可测：单测要钉住「成功路径到底有没有走到扣费、传的是不是
// 这份 usage」，而 finishLog 会真的写库、真扣钱，没法在单测里直接跑。
var anthropicBill = func(s *Server, res *app.FailoverResult, at *app.AttemptResult, model string, stream bool, usage app.Usage) {
	// ttft 传 -1：本端点没有独立测量首字时间，-1 是既有的「未测量」标记
	// （见 LogRequest：非流式一律强制 -1）。写 0 会被读成「首字立刻到达」。
	s.finishLog(res, at, model, true, stream, usage, -1, qualityMeta{})
}
