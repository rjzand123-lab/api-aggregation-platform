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
	Client      *Client
	Source      map[string]any
	SourceKey   map[string]any
	Model       string
	Stream      bool
	Success     bool
	HTTP        int
	MS          int
	TTFTMs      int
	Chars       int
	Error       string
	Tokens      Usage
	Body        []byte
	ErrorBody   []byte
	RequestedAt time.Time
	RecvAt      time.Time
	SentAt      time.Time
	RespAt      time.Time

	// PendingID 入口占位行的 request_logs.id（0 = 没有占位行，结束时就新插一行）
	//
	// 见 logging_pending.go：请求一进来先写 status=2 的占位行，结束时用这个 id
	// 回填整行并改成 0/1。为 0 时（后台测试、老调用点）走原来的 INSERT。
	PendingID int64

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

	// ErrorSource 错误来源（upstream / platform / network，空 = 未判定）
	//
	// 由调用方按「这次失败发生在哪一层」判定后传入：
	//   upstream —— 上游真的返回了 HTTP 错误（我们把它的状态码透传出去）
	//   platform —— 我们自己拒绝（冷却/无源/参数校验/密钥无效）
	//   network  —— 没拿到上游 HTTP 响应（连接失败、超时、客户端断开）
	//
	// 为什么不让 LogRequest 自己猜：只有调用现场知道 at.HTTP 是上游给的
	// 还是我们兜底写的（chatWriteFailure 里 code<400 时会改成 502）。
	// 在日志层反推必然出错，而这正是要区分的东西。
	ErrorSource string

	// IsAdminTest 本次是否为管理端「单行可用性测试」触发的请求
	//
	// 为什么需要单独一列（2026-11-26）：测试请求与真实请求共用同一条上游
	// 出口，日志页混在一起时管理员无法分辨「这条是我刚点的测试」还是
	// 「这条是用户真实调用」。更关键的是**计费口径不同**——测试不扣任何
	// 用户钱包，但日志里仍记录 cost（能看出测试烧了多少钱），
	// 若不加标记，月度对账会把测试金额算进营收。
	//
	// 测试请求的 client_key_id 恒为 NULL（不属于任何客户端密钥）。
	IsAdminTest bool

	// IP 请求来源三值快照（2026-12-11，见 clientip_info.go 的文件头）
	//
	// 为什么三列都要：只看最终 IP 时，「套了代理」与「真的从那个 IP 来」
	// 在日志里长得一模一样。三列并排才能事后识别「客户端自己塞了
	// X-Forwarded-For」——那是换 IP 绕过限速的典型特征。
	//
	// 取不到时（后台测试日志、老调用点）三列都是空串，不写 NULL：
	// 让「没记」与「记了但是空」在查询时是同一种形态。
	IPInfo IPInfo

	// SessionFP 会话指纹（2026-12-15）：转发层做会话粘性用的那个值，原样落库。
	//
	// 为什么落的必须是它、不能另算一遍：日志要与绑定键对得上，
	// 两套哈希会让「日志显示同一对话」与「实际换了账号」互相矛盾。
	SessionFP       string
	SessionMsgCount int
}

// 错误来源常量（写入 request_logs.error_source）
const (
	// ErrSourceUpstream 上游返回了 HTTP 错误，我们把它的状态码透传给客户端
	ErrSourceUpstream = "upstream"
	// ErrSourcePlatform 本站自己拒绝（冷却/无源/参数校验/密钥无效）
	ErrSourcePlatform = "platform"
	// ErrSourceNetwork 没拿到上游 HTTP 响应（连接失败/超时/客户端断开）
	ErrSourceNetwork = "network"
)

// dbErrSource 错误来源入库值：空串写 NULL（无错误或未判定）
func dbErrSource(s string) any {
	if s == "" {
		return nil
	}
	return s
}
