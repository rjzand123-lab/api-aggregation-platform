// 故障切换与重试：源内密钥随机化、同源换模型、多备源遍历、429 挂起重试、源级冷却回写。
// 豁免：214 行（200 目标线之上，240 死线之下）。原因：本文件只剩重试常量（SourceKeyMaxFail / 429 等待预算等）、bindCtx 结构体与 RateLimitCodes 判定，是故障切换策略的「参数与类型定义处」；行为实现已在 failover_part2~5 / failover_attempt / failover_keys。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 严格对齐 PHP common/proxy-retry.php + common/proxy-failover.php。
// 这是数据面最核心的一段，每条策略都有明确的线上依据：
//   - 密钥随机起始：避免总是先打第一个 Key 导致它先被限流
//   - 有备源可切时完全不等待：否则白等十几秒，用户体感就是没反应
//   - 上限 55s < 外层 60s：超过仍 429 就快速失败，让客户端拿 Retry-After 自行退避
//   - 连续 2 个 key 无 HTTP 响应就跳出本源：避免 5 个 key × 60s 干等
//   - 流式只在「已输出内容」时短路：避免客户端收到两段回复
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

// bindCtx 会话绑定与密钥独占的上下文
//
// 单独打包成一个结构体而不是往每个函数再加两三个参数：
// trySource → tryBackups → trySource → trySourceKeys 是四层调用链，
// 逐个加参数会让签名迅速膨胀，且新增一项配置就要改四处。
//
// 零值 = 两个功能都关闭（行为与改造前完全一致），因此旧调用方无需感知。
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

	// LastSource 最后真正失败的那个源。
	//
	// 为什么必须单独记（2026-11-23 修复）：failover 会先试初始源、再依次试备源，
	// 而落日志时用的是 FailoverResult.Source（初始选源）。于是「初始源 A、实际
	// 失败在备源 B」的场景里，request_logs.source_id 记成 A、错误消息里却写着 B：
	//
	//	source_id = 74（超算中心）  错误消息 = 源「moss」#77 ...
	//
	// 后果是 A 被反复记失败并进入冷却，B 的 fail_count 始终为 0——真正坏的源
	// 没被标记，无辜的源被砍掉，可用容量凭空减少。排查时也完全对不上号。
	LastSource map[string]any

	// Payload 实际发往上游的请求体（仅失败时保留，供 payload_log 落盘排查）。
	//
	// 为什么需要：上游 400 只说一句 invalid_request，不告诉你是哪个字段；
	// 而没有原始请求体就无法逐字段比对「我们能发什么 / 上游不认什么」。
	// 之前日志里 Body 恒为 nil（见 chat.go 的 Body: nil），导致这类问题只能靠猜。
	// 只在失败时赋值：成功请求体通常是几十上百 KB，没必要常驻内存。
	Payload []byte

	// ClientMessage 可以安全返回给 API 调用方的错误消息（脱敏后）。
	//
	// 为什么要把「内部诊断」和「对外文案」分开：
	// FailoverResult 的 Error 是给管理员排查用的，里面刻意写了源名、源 id、
	// 密钥 id 与备注、以及**实际发给上游的真实模型名**（如 nex-n2.6-2026-11-05）。
	// 这些一旦原样返回给终端用户，等于把后端的渠道结构、真实模型、密钥编号
	// 全部泄出去——而用户那边看到的本该是自己请求的别名（如 deepseek-flash）。
	//
	// 所以：Error 只落日志；客户端拿 ClientMessage。为空时由上层回落为
	// 一条通用文案（宁可少说，不可多说）。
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
