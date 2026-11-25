// 请求日志与计费扣款。
//
// 对齐 PHP common/proxy-logger.php（log_request）与 common/billing-core.php（billing_charge）。
// 关键点：
//   - 429 只计请求数、不累加 consecutive_fail（限流是源级状态，不是密钥失效；
//     否则重试几轮后唯一的 Key 会被误降级，表现为「明明只有一个源却提示限流冷却」）
//   - 400/404/413/422 与 2xx 只计失败数、不累加 consecutive_fail（是请求问题不是密钥问题）
//   - 成功时累加 usage_totals（独立表，清空日志不影响累计，BIGINT 无上限）
//   - 扣费后立即失效该密钥的 auth 缓存，否则封顶检查会滞后一个 TTL 被并发打穿
package app

import (
	"time"
)

// LogParams 日志参数
type LogParams struct {
	Client    *Client
	Source    map[string]any
	SourceKey map[string]any
	Model     string
	Stream    bool
	Success   bool
	HTTP      int
	MS        int
	TTFTMs    int
	Chars     int
	Error     string
	Tokens    Usage
	Body      []byte
	ErrorBody []byte
	RequestedAt time.Time
	RecvAt      time.Time
	SentAt      time.Time
	RespAt      time.Time

	// 质量诊断字段（与 request_logs 列同名，随同一次 INSERT 写入）
	MessagesCount   int
	PromptCharsSent int
	TrimApplied     int
	TrimmedMsgCount int
	ToolsCount      int

	// Quality 诊断袋快照：protocol_findings / response_state / parameter_profile /
	// upstream_model / finish_reason / tool_calls_count / model_identity_changed 等。
	// 为 nil 时这些列一律写 NULL（开关关闭时的默认路径）。
	Quality map[string]any
}
