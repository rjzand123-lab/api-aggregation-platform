// Anthropic 端点（/v1/messages）成功路径的计费接线。
//
// 为什么单独成文件：chat_part3.go 已接近 200 行目标线，而「口径」这件事
// 值得集中一处说明——它必须与 chat 端点逐字一致，任何分叉都是账目对不上。
package httpsrv

import "aiapigo/internal/app"

// anthropicBill 成功路径的「写日志 + 扣费」出口。
// 复用 chat 端点 finishLog，保证 billModel、keyID（贡献者折扣）、stream
// （流式才允许透支）三项口径不分叉；抽成变量便于单测钉住扣费与 usage。
// qmeta 携带诊断袋快照，由流水线统一提供。
// 详细决策记录已移入知识库与提交说明。
var anthropicBill = func(s *Server, res *app.FailoverResult, at *app.AttemptResult, model string, stream bool, usage app.Usage, qmeta qualityMeta) {
	// ttft 传 -1：本端点没有独立测量首字时间，-1 是既有的「未测量」标记
	// （见 LogRequest：非流式一律强制 -1）。写 0 会被读成「首字立刻到达」。
	s.finishLog(res, at, model, true, stream, usage, -1, qmeta)
}
