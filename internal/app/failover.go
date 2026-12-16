// 故障切换与重试：重试常量、bindCtx 与 RateLimitCodes 判定（行为实现见 failover_part2~5）。
// 策略：密钥随机起始防限流；有备源可切时不等待；429 上限 55s 让客户端退避。
package app

import (
	"aiapigo/internal/risk"
	"io"
	"strings"
	"time"
)

// 重试常量（与 PHP 完全一致）
const (
	// 单 Key 连续失败上限：超过自动跳过
	SourceKeyMaxFail = 3

	// 429 首轮快速重试间隔（秒）
	SourceKeyRetryFirstWait = 2
	// 429 持续时的探测间隔（秒）
	SourceKeyRetryProbeWait = 4
	// 429 挂起总预算（秒），必须小于外层 V1WaitMaxTotal
	SourceKeyRetryMax = 55

	// 多备源遍历上限默认值（settings.failover_max_sources 可覆盖）
	defaultFailoverMaxSources = 3
)

// bindCtx 会话绑定与密钥独占的上下文（零值 = 两个功能都关闭，旧调用方无需感知）。
type bindCtx struct {
	// ClientKeyID 客户端密钥 id（会话绑定的隔离维度）
	ClientKeyID int
	// SourceID 当前源 id（会话绑定的隔离维度）
	//
	// 必须按源隔离：密钥 id 是 source_keys 的全局主键，不同源不通用。
	// 不含源 id 时，failover 切到备源成功后会把绑定写成备源的密钥 id，
	// 回到原源就读到一把不在自己候选里的 id → 账号漂移（实测复现）。
	SourceID int
	// Fingerprint 会话指纹（空 = 无法识别会话，不做绑定）
	Fingerprint string
	// MsgCount 本次请求的 messages 条数（识别「换了新对话」用）
	//
	// 同一段对话消息数只增不减，新对话一定从少量消息开始；据此判断
	// 指纹相同但其实是新对话的情形（详见 sessionbind.go 的 sessionBindState）。
	MsgCount int
	// Affinity 是否启用会话粘性
	Affinity bool
	// SkipSessionLock 只在本次请求的无响应超时追加轮次中临时打开。
	// 不写回会话配置；换号成功后仍由 onKeySuccess 更新绑定。
	SkipSessionLock bool
	// BoundRoute 选源阶段命中的全局会话绑定（nil = 新会话）
	//
	// 2026-11-30 整改新增：成功写绑定时需要知道「上一代绑定是什么」，
	// 才能正确算出 generation 与迁移原因。放在 ctx 里传递，
	// 避免为了一个只读值再加函数参数（failover 调用链已经很深）。
	BoundRoute *SessionRoute
	// ClientModel 客户端请求的模型名（写绑定时记 LastModel 供审计）
	ClientModel string
	// Exclusive 是否启用密钥独占
	Exclusive bool
	// UserID 调用者用户 id（0 = 超级密钥/未知）
	//
	// 用途：贡献者调用时**优先选中自己贡献的上游密钥**。
	// 不传这个字段的话，贡献者贡献了账号却轮不到自己用，
	// 「免费调用自己的账号」这个权益就形同虚设。
	UserID int
}

// AttemptResult 一次上游尝试的结果
type AttemptResult struct {
	OK         bool
	HTTP       int
	Body       []byte
	Error      string
	RetryAfter int
	NoContent  bool
	// TrimmedForOverflow 本次是「上游报超限 → 裁掉最旧历史 → 重试成功」的结果
	TrimmedForOverflow bool
	// 流式响应体（OK 且 stream 时非 nil）
	StreamBody io.ReadCloser
	Duration   time.Duration
	// Streamed 是否已向客户端输出过内容（流式短路判定用）
	Streamed bool
	// NoResponseTimeout 是拿到 HTTP 响应头之前的超时，尚未向客户端输出任何内容。
	NoResponseTimeout bool

	// LastKey 最后尝试的那个密钥行（失败时也要落日志：否则
	// request_logs 的 source_key_note 恒为空，排查时不知道是哪把 key 挂的）。
	// 只在失败路径使用，成功路径由 FailoverResult.SourceKey 承载。
	LastKey map[string]any

	// LastSource 最后真正失败的那个源：日志与冷却按它记账，避免记成初始选源。
	LastSource map[string]any

	// Payload 实际发往上游的请求体（仅失败时保留，供 payload_log 落盘排查）。
	Payload []byte

	// ClientMessage 可安全返回给 API 调用方的错误消息（脱敏）；Error 只落日志。
	ClientMessage string

	// 三段耗时绝对时间点（落 request_logs 的 recv_at/sent_at/resp_at）。
	// 只有 Duration 总耗时无法区分瓶颈在网络、上游还是自身处理。
	SentAt time.Time
	RespAt time.Time

	// UpstreamCode 上游原样报的业务错误码（日志用，便于对照上游文档）
	//
	// 与 HTTP 状态码互补：Trae 的 4026（上下文超限）、豆包的 710022004
	// （人机验证）、iFlow 的 434（apiKey 无效）都是 HTTP 200 里的业务码，
	// 光看状态码完全分辨不出来。提取逻辑见 upstream_code.go。
	UpstreamCode string

	// UpstreamCodeNorm 归一后的稳定对外错误码（返回客户端用）
	//
	// 上游措辞会变（context_length_exceeded / maximum context length …），
	// 客户端不能跟着漂移，因此对外只给这一组固定值。
	UpstreamCodeNorm string

	// QuotaExhausted 本次失败是否因「上游每日额度耗尽」
	//
	// 单独标记的原因：额度耗尽也用 429 对外（客户端该退避），但**绝不能**
	// 触发源级限流冷却——密钥级已按刷新时刻冷却，源级再锁 60 秒会让
	// 同源其它还有额度的账号被连带跳过（多账号渠道直接少容量）。
	QuotaExhausted bool

	// RiskBlocked 是本地最终闸门结论，不是上游响应；不得冷却账号或换源。
	RiskBlocked bool
	RiskVerdict *risk.Verdict
	RiskBody    map[string]any
	RiskAudited bool
}

// FailoverResult 故障切换最终结果
type FailoverResult struct {
	Client      *Client
	Result      *AttemptResult
	Source      map[string]any
	SourceKey   map[string]any
	Switched    bool
	Model       string
	KeyCooldown bool
	NoCredit    bool

	// 请求三段耗时（毫秒级，落 request_logs 的 recv_at/sent_at/resp_at）。
	// 用于区分「网络慢 / 上游慢 / 我们自己处理慢」——没有这三个点，
	// 日志里只有一个 response_ms 总耗时，出问题无法定位瓶颈在哪一段。
	RecvAt time.Time // 收到客户端请求
	SentAt time.Time // 发出上游请求
	RespAt time.Time // 上游响应返回

	// AttemptBody 本次成功尝试实际使用的请求体（仅 raw 路径填充）。
	//
	// 用途：切换备源后日志与诊断要能反映「这次真正发出去的是什么」，
	// 而不是主源那份——两者可能因预算不同而消息条数不同。
	AttemptBody map[string]any
	// AttemptIdentity 本次成功尝试的模型身份（仅 raw 路径填充）。
	//
	// 用途：落 upstream_model / capability_model_id，使日志能回答
	// 「这个请求在哪个源上用了哪个能力配置」。
	AttemptIdentity ModelIdentity

	// IPInfo 本次请求的来源 IP 快照（2026-12-11，见 clientip_info.go）。
	//
	// 由 ProxyWithFailover / ProxyWithFailoverRaw 从 ctx 取出后挂在这里，
	// 使**所有**输出路径（流式/非流式/失败/Anthropic）写日志时都能拿到
	// 同一份快照，不必给每个 finishLog/logFailure 加参数。
	IPInfo IPInfo

	// SessionFP 本次请求的会话指纹（2026-12-15），由转发层从传入的 sess 原样带出。
	//
	// 与 IPInfo 同理：挂在结果上，让每条输出路径写日志时都能拿到，
	// 不必给 finishLog / logFailure 再加两个参数。
	SessionFP       string
	SessionMsgCount int

	// PendingLogID 入口占位行的 request_logs.id（2026-12-16，见 logging_pending.go）
	//
	// 挂在这里与 IPInfo / SessionFP 同理：四条输出路径（chat 成功/失败、流式、
	// Anthropic）写日志时都要用它回填同一行，否则会各插一行、日志页出现重复。
	// 为 0 表示没有占位行，走原来的 INSERT。
	PendingLogID int64
}

// FailoverMaxSources 备源遍历上限（夹紧 1-8）
func (a *App) FailoverMaxSources() int {
	n := a.SettingInt("failover_max_sources", defaultFailoverMaxSources)
	if n < 1 {
		return 1
	}
	if n > 8 {
		return 8
	}
	return n
}

// RateLimitCodes 该源的限流状态码集合（默认仅 429）
func RateLimitCodes(src map[string]any) map[int]bool {
	raw := strOf(src, "rate_limit_codes")
	if strings.TrimSpace(raw) == "" {
		return map[int]bool{429: true}
	}
	out := map[int]bool{}
	for _, part := range strings.Split(raw, ",") {
		if n, ok := toIntStrict(strings.TrimSpace(part)); ok && n > 0 {
			out[n] = true
		}
	}
	if len(out) == 0 {
		return map[int]bool{429: true}
	}
	return out
}
