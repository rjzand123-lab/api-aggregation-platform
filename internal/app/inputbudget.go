// 输入预算探测：算出某个模型**实际能吃多少输入 token**。
//
// ## 为什么必须有这个模块
//
// model_meta.context_window 是上游的**标称窗口**，不等于可用输入量：
//
//	标称窗口 262144 的 glm-5.3-flash，实测最大成功 prompt_tokens 只有 152,884
//	标称窗口 1048576 的 deepseek-flash，实测最大成功 318,891
//
// 按标称值判断「安全」会发出上游接不住的请求，结果是两种静默失败：
//
//	4026 错误信封（能识别）
//	200 + prompt_tokens=0（表面完全正常，用户看到空回复、平台白烧算力）
//
// 后者在 2026-11-27 一天出现 38 条、约 2009 万字符。
//
// ## 两个数据来源，按可靠性排序
//
//	① 历史日志反推（本文件）——零成本、零风险，不打扰上游
//	   直接查 request_logs：该模型成功过的最大 prompt_tokens 就是硬下限，
//	   再结合 zero_usage 样本往下压。数据量够就直接用。
//	② 主动二分探测（inputbudget_probe.go）——只在历史数据不足时用
//
// 优先 ①：它基于**已发生的事实**，比任何探测都可信，且不消耗上游额度。
package app

// 输入预算探测的常量
const (
	// inputBudgetSafetyRatio 安全系数：在「历史最大成功值」基础上留的余量
	//
	// 取 0.95 而不是 >1：历史最大成功值是**已经跑通的硬事实**，理论上
	// 可以直接当上限用。留一点余量是为了吸收「同样 token 数但内容构成不同」
	// 带来的差异（CJK 密集的 prompt 与代码 prompt 在同样 token 数下，
	// 上游内部的注意力占用可能不同）。
	inputBudgetSafetyRatio = 0.95

	// inputBudgetMinSamples 历史样本数达到多少才敢直接回填
	//
	// 太少的话「最大成功值」可能只是碰巧没探到边界，回填后会把上限
	// 压得过低（误判超限 → 无谓裁剪或拒绝）。20 条是经验值：
	// 正常有流量的模型一天就超过这个数。
	inputBudgetMinSamples = 20

	// inputBudgetMinTokens 回填值的最低门槛
	//
	// 低于这个数说明历史请求都很小（可能只是测试），不能据此断言
	// 「该模型只能吃这么多」——那会把一个 1M 窗口的模型误标成 8000。
	// 低于门槛时不回填，保持 NULL（退回标称窗口 + 主动探测）。
	inputBudgetMinTokens = 32000
)

// inputBudgetSample 单个 (源,模型) 的历史统计
type inputBudgetSample struct {
	SourceID int
	Model    string
	// OkCount 成功请求数
	OkCount int
	// MaxOkTokens 成功请求里的最大 prompt_tokens（上游实际回报，最可信）
	MaxOkTokens int
	// ZeroCount 零用量请求数（HTTP 200 但上游没报 token = 疑似超限）
	ZeroCount int
	// MinZeroTokens 零用量请求里的**最小** prompt_tokens
	//
	// 用最小值而不是最大值：它代表「最早暴露问题的规模」，
	// 真实上限一定 ≤ 它（因为在这个规模已经失败了）。
	MinZeroTokens int
}
