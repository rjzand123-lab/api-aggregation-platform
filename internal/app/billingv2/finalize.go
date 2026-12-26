// 终态计费决策层（p6-billing-tokenplan §4.2）：把每次请求的终态映射成「结多少、怎么估算、标什么」的纯规则。
// dec := DecideTerminal(terminalInput)   // 纯决策：Settle / Release / 保留
// dec.Apply(holds, logs, now)            // 薄执行层：按决策调用 Holds 接口
// 只依赖 Holds / RequestLogs 两个小接口，不 import、不修改 hold.go 的实现；幂等键由 hold 实现内部拼。详见 ADR 0006 §5。
package billingv2

import (
	"errors"
	"fmt"
	"time"

	"aiapigo/internal/app/money"
)

// TerminalKind 请求终态分类（由调度/流式读端按实际发生的结束方式给出）
type TerminalKind string

const (
	// KindCompleted 正常完成（非流式 / 流式正常收尾）
	KindCompleted TerminalKind = "completed"
	// KindUpstreamFailed 上游失败且未产生任何内容（429/5xx/连接失败等）
	KindUpstreamFailed TerminalKind = "upstream_failed"
	// KindClientDisconnect 客户端主动断开（流式）
	KindClientDisconnect TerminalKind = "client_disconnect"
	// KindUpstreamAborted 上游中断（流中途异常 / 重置）
	KindUpstreamAborted TerminalKind = "upstream_aborted"
	// KindTimeout 请求超时
	KindTimeout TerminalKind = "timeout"
)

// billing_status 取值（p6-billing-tokenplan §3.2 request_logs.billing_status）
const (
	StatusPending  = "pending"
	StatusHeld     = "held"
	StatusSettled  = "settled"
	StatusReleased = "released"
	StatusFailed   = "failed"
	StatusReversed = "reversed"
)

// 终态原因（写入 settle/release 的 detail / request_logs，用于审计区分）
const (
	ReasonCompleted          = "completed"
	ReasonUpstreamFailed     = "upstream_failed"
	ReasonClientDisconnect   = "client_disconnect"
	ReasonUpstreamAborted    = "upstream_aborted"
	ReasonUpstreamTimeout    = "upstream_timeout"
	ReasonBillingWriteFailed = "billing_write_failed"
	ReasonRecovered          = "recovered"
)

// ErrBillingWrite 结算/释放写库失败（记账失败，不是业务失败）。
//
// 调用方必须用 errors.Is(err, ErrBillingWrite) 判断：此时 hold 保持 active，
// 响应照常返回，由 Worker 补偿；**不能**当作「已扣费」或「已释放」。
var ErrBillingWrite = errors.New("billingv2: 结算写库失败")

// Usage 本次终态的用量输入（来自上游 usage 或已发送内容计数）
//
// HasUsage 表示上游是否返回过 usage 对象；HasPrompt / HasCompletion 表示
// 对应字段是否真实存在（部分 Usage 场景可能只有其中一个）。
type Usage struct {
	Prompt        int64
	Completion    int64
	Cached        int64
	HasUsage      bool
	HasPrompt     bool
	HasCompletion bool
}

// PriceSnapshot 价格快照的最小输入（结算只认快照，绝不重新取当前价）
//
// 费率单位：µ 元 / 百万 token（与 money.MulDiv 的计价口径一致）。
// 系数为 millionths（1_000_000 = 1.0 倍），乘在最终金额上。
type PriceSnapshot struct {
	// InputMicrousd 未命中缓存的输入单价（µ 元 / 百万 token）
	InputMicrousd int64
	// OutputMicrousd 输出单价（µ 元 / 百万 token）
	OutputMicrousd int64
	// CacheReadMicrousd 缓存命中输入单价；0 表示按 InputMicrousd 计
	CacheReadMicrousd int64
	// Factor 综合系数（等级/跨档/套餐等，millionths）；0 表示 1.0 倍
	Factor int64
	// Free 免费模型：仍记消耗与快照，金额为 0
	Free bool
}

// Estimate 调用方已经算好的估算 token 数（阶段 5 估算器：EstTokensText 等）。
//
// 决策层不直接 import 估算器、也不读文本——把「怎么估」留在调用方，这里只
// 决定「缺哪些字段要估、估完标什么」。HasPrompt/HasCompletion 为 false 时
// 即便数值 > 0 也视为「没估过」。
type Estimate struct {
	Prompt        int64
	HasPrompt     bool
	Completion    int64
	HasCompletion bool
}

// TerminalInput 终态决策的全部输入
type TerminalInput struct {
	RequestID string
	Kind      TerminalKind
	Stream    bool
	// Usage 上游返回的 usage（HasUsage=false 表示上游完全没给 usage）
	Usage Usage
	// OutputChars 已发送给客户端的输出字符数（流式断开/中断/超时估算用）
	OutputChars int64
	// Estimate 调用方按阶段 5 估算器算出的输入/输出估算 token
	Estimate Estimate
	// Price 本次请求的价格快照（预扣时锁定）
	Price PriceSnapshot
	// HoldAmountU 预扣金额（µ 元）；0 表示调用方没有预扣（无需封顶）
	HoldAmountU int64
}

// TerminalAction 决策动作
type TerminalAction string

const (
	// ActionSettle 结算（带实际金额）
	ActionSettle TerminalAction = "settle"
	// ActionRelease 释放预扣（未产生内容，不计费）
	ActionRelease TerminalAction = "release"
	// ActionHoldFailed 结算决策失败（如计价溢出）：hold 保持 active 交 Worker
	ActionHoldFailed TerminalAction = "hold_active"
)

// TerminalDecision 终态决策结果
//
// Action 三选一：Settle / Release / HoldFailed（不做账务，hold 保持 active）。
// 三条路径互斥，便于测试逐条断言和调用方直接 switch。
type TerminalDecision struct {
	Action    TerminalAction
	RequestID string
	Kind      TerminalKind
	Reason    string

	// ActualU 结算金额（Action=Settle 时有效，≥ 0；免费模型为 0）
	ActualU int64
	// Usage 参与结算的最终用量（估算过的字段会被替换，便于日志与明细）
	Usage Usage
	// EstimatedFields 被估算补上的字段名（"prompt"/"completion"）
	EstimatedFields []string
	// NoUsage 上游完全没给 usage（按估算计费），账单须标「估算」
	NoUsage bool
	// BillingStatus request_logs.billing_status 的目标值
	BillingStatus string
	// MarkClientDisconnect 该终态在 request_logs 上记 client_disconnect
	MarkClientDisconnect bool
	// AnomalyCandidate 无 Usage 计费 → 生成对账异常候选（no_usage 比例监控）
	AnomalyCandidate bool
	// Detail 结算/释放的审计明细（写 detail_json 的整份）
	Detail map[string]any
}

// DecideTerminal 按 §4.2 表把一次终态映射成结算/释放/保留的纯决策（不做 I/O，不改状态）。
// 规则（自上而下即优先级）：1) 上游失败且未产生内容 → Release（有内容则按内容结）；
// 2) 未产生输出且终态非正常完成（首个 token 前断开、超时、上游中断）→ Release；
// 3) 其余 → Settle：完整 Usage 用真实值；部分 Usage 缺项按估算并标 estimated_fields；无 Usage 按估算并标 no_usage；
// 免费模型 ActualU=0 但仍 Settle 以记录消耗与快照。完整规则表见 ADR 0006 §5。
func DecideTerminal(in TerminalInput) TerminalDecision {
	d := TerminalDecision{
		RequestID: in.RequestID,
		Kind:      in.Kind,
		Usage:     in.Usage,
		Detail:    map[string]any{"kind": string(in.Kind), "stream": in.Stream},
	}

	// 归一化：负数视为缺失
	u := in.Usage
	if u.Prompt < 0 {
		u.Prompt = 0
	}
	if u.Completion < 0 {
		u.Completion = 0
	}
	if u.Cached < 0 {
		u.Cached = 0
	}
	est := in.Estimate
	if !est.HasPrompt || est.Prompt < 0 {
		est.Prompt = 0
	}
	if !est.HasCompletion || est.Completion < 0 {
		est.Completion = 0
	}

	// 「有没有产生内容」：输出 token 或已发送字符任一为正即可。
	// 输入不算内容产出——上游 429/5xx 之前没有任何输出时不该收费。
	producedOutput := u.Completion > 0 || est.Completion > 0 || in.OutputChars > 0

	// 1) 上游失败（未产生内容）→ 不计费，释放预扣
	if in.Kind == KindUpstreamFailed && !producedOutput {
		d.Action = ActionRelease
		d.Reason = ReasonUpstreamFailed
		d.BillingStatus = StatusReleased
		return d
	}

	// 2) 未产生输出且不是正常完成（客户端在输出前断开、超时、上游中断）→ 释放
	if !producedOutput && in.Kind != KindCompleted {
		d.Action = ActionRelease
		d.Reason = releaseReason(in.Kind)
		d.BillingStatus = StatusReleased
		if in.Kind == KindClientDisconnect {
			d.MarkClientDisconnect = true
		}
		return d
	}

	// 3) 进入结算：补全 usage 字段
	final := Usage{
		HasUsage:      u.HasUsage,
		Prompt:        u.Prompt,
		Completion:    u.Completion,
		Cached:        u.Cached,
		HasPrompt:     u.HasPrompt,
		HasCompletion: u.HasCompletion,
	}
	var estimated []string
	noUsage := !u.HasUsage

	// 输入：真实字段缺失时用估算补
	if !final.HasPrompt {
		final.Prompt = est.Prompt
		final.HasPrompt = true
		if noUsage || est.Prompt > 0 {
			estimated = append(estimated, "prompt")
		}
	}
	// 输出：真实字段缺失时用调用方估算值；没有估算时用已发送字符折算
	if !final.HasCompletion {
		if est.HasCompletion {
			final.Completion = est.Completion
		} else if in.OutputChars > 0 {
			final.Completion = EstimateOutputTokens(in.OutputChars)
		}
		final.HasCompletion = true
		if noUsage || final.Completion > 0 {
			estimated = append(estimated, "completion")
		}
	}

	// 上游完全没给 usage 时，所有字段都是估算（即使恰好为 0 也标 no_usage）。
	if noUsage {
		d.NoUsage = true
		d.AnomalyCandidate = true
	}

	actual, err := costOf(in.Price, final)
	if err != nil {
		// 计价溢出属于程序/配置错误：决策层不静默取 0，转成「保留 hold」，
		// 让 Worker 与告警看到具体原因，而不是把错误金额记成 0。
		d.Action = ActionHoldFailed
		d.Reason = ReasonBillingWriteFailed
		d.BillingStatus = StatusFailed
		d.Detail["error"] = err.Error()
		return d
	}

	// 实际金额不能超过预扣：超出部分本层不擅自放大（§3.3 的补扣策略由 hold
	// 实现决定），先按预扣封顶并在明细里留痕，便于对账发现估算偏小。
	if in.HoldAmountU > 0 && actual > in.HoldAmountU {
		d.Detail["clamped_from_u"] = actual
		d.Detail["clamped_to_u"] = in.HoldAmountU
		actual = in.HoldAmountU
	}

	d.Action = ActionSettle
	d.ActualU = actual
	d.Usage = final
	d.EstimatedFields = estimated
	d.BillingStatus = StatusSettled
	d.Detail["usage"] = map[string]any{
		"prompt": final.Prompt, "completion": final.Completion, "cached": final.Cached,
	}
	if d.NoUsage {
		d.Detail["no_usage"] = true
	}
	if len(estimated) > 0 {
		d.Detail["estimated_fields"] = estimated
	}
	if in.Kind == KindClientDisconnect {
		d.MarkClientDisconnect = true
	}
	d.Reason = settleReason(in.Kind)
	return d
}

// settleReason 结算路径的原因标签
func settleReason(kind TerminalKind) string {
	switch kind {
	case KindClientDisconnect:
		return ReasonClientDisconnect
	case KindTimeout:
		return ReasonUpstreamTimeout
	case KindUpstreamAborted:
		return ReasonUpstreamAborted
	}
	return ReasonCompleted
}

// releaseReason 未产生输出而释放时记的原因
func releaseReason(kind TerminalKind) string {
	switch kind {
	case KindTimeout:
		return ReasonUpstreamTimeout
	case KindClientDisconnect:
		return ReasonClientDisconnect
	case KindUpstreamAborted:
		return ReasonUpstreamAborted
	case KindUpstreamFailed:
		return ReasonUpstreamFailed
	}
	return ReasonCompleted
}

// costOf 按价格快照算本次终态的实际金额（µ 元，整数、roundHalfUp、每步走 money.MulDiv、溢出返回错误）。
//
// 费用 = round(输入未命中 × 输入单价 / 1e6) + round(缓存命中 × 缓存单价 / 1e6) + round(输出 × 输出单价 / 1e6)，
// 再乘以系数（× Factor / 1e6）。免费模型（Free）返回 0 且不报错。
func costOf(p PriceSnapshot, u Usage) (int64, error) {
	if p.Free {
		return 0, nil
	}
	input, output := p.InputMicrousd, p.OutputMicrousd
	if input < 0 || output < 0 || p.CacheReadMicrousd < 0 {
		return 0, fmt.Errorf("%w: 单价为负", ErrInvalid)
	}
	hit := u.Cached
	if hit < 0 {
		hit = 0
	}
	if hit > u.Prompt {
		hit = u.Prompt
	}
	miss := u.Prompt - hit
	cachePrice := p.CacheReadMicrousd
	if cachePrice == 0 {
		cachePrice = input
	}
	parts := []struct {
		tokens int64
		price  int64
	}{
		{miss, input},
		{hit, cachePrice},
		{u.Completion, output},
	}
	var total int64
	for _, part := range parts {
		if part.tokens <= 0 || part.price <= 0 {
			continue
		}
		v, err := money.MulDiv(part.tokens, part.price, 1_000_000)
		if err != nil {
			return 0, fmt.Errorf("%w: 计价溢出: %v", ErrInvalid, err)
		}
		total, err = money.Add(total, v)
		if err != nil {
			return 0, fmt.Errorf("%w: 计价溢出: %v", ErrInvalid, err)
		}
	}
	if p.Factor != 0 && p.Factor != money.Mill {
		v, err := money.MulPercent(total, p.Factor)
		if err != nil {
			return 0, fmt.Errorf("%w: 系数计算溢出: %v", ErrInvalid, err)
		}
		total = v
	}
	return total, nil
}

// ---- 决策执行层 ----

// Holds 终态执行层依赖的账务接口（由 StoreHolds 适配 *Store 满足；测试可自造）。
type Holds interface {
	// Get 按请求号取 hold（不存在返回 ErrNotFound）
	Get(requestID string) (*Hold, error)
	// Settle 结算：actualU ≤ 预扣退差额，> 预扣按策略补扣；幂等（重复调用视为已成功）
	Settle(requestID string, actualU int64, detail map[string]any) error
	// Release 释放冻结；幂等。hold 已非 active（如已结算）时返回 ErrConflict。
	Release(requestID string, reason string) error
}

// StoreHolds 把 *Store 适配成 Holds（终态执行层默认实现，不修改 hold.go）。
//
// *Store.Settle 重复调用返回 Created=false, nil（幂等预查，不改余额），这里转成 ErrConflict 让 Apply 记 AlreadyDone；
// hold 非 active（如已 released 再 Settle）的 ErrConflict 原样透传。详见 ADR 0006 §5。
type StoreHolds struct {
	Store  *Store
	Policy SettlePolicy
}

// Get 实现 Holds。
func (h StoreHolds) Get(requestID string) (*Hold, error) {
	if h.Store == nil {
		return nil, fmt.Errorf("%w: store 未初始化", ErrInvalid)
	}
	return h.Store.GetHold(requestID)
}

// Settle 实现 Holds：把 detail 转成 SettleDetail.Fields（落 meta_json）。
func (h StoreHolds) Settle(requestID string, actualU int64, detail map[string]any) error {
	if h.Store == nil {
		return fmt.Errorf("%w: store 未初始化", ErrInvalid)
	}
	res, err := h.Store.Settle(requestID, actualU, SettleDetail{Fields: detail}, h.Policy)
	if err != nil {
		if errors.Is(err, ErrDuplicateKey) {
			// 并发撞幂等键：Store 内部已重放，走到这里当成功
			return nil
		}
		return err
	}
	if res != nil && !res.Created {
		// 幂等重放：该请求此前已结算（重复回调/重复终态），按冲突上报，
		// 由 Apply 记为 AlreadyDone，不重复写标记也不重复扣。
		return fmt.Errorf("%w: 请求 %s 已结算（幂等重放）", ErrConflict, requestID)
	}
	return nil
}

// Release 实现 Holds（hold.go 统一为 (*ReleaseResult, error) 返回）。
//
// 幂等键冲突当成功；已 settled/reversed 的 hold 再释放返回 ErrConflict，
// 原样透传，由 Apply 计为 AlreadyDone 并写对应状态标记。
func (h StoreHolds) Release(requestID string, reason string) error {
	if h.Store == nil {
		return fmt.Errorf("%w: store 未初始化", ErrInvalid)
	}
	if _, err := h.Store.Release(requestID, reason); err != nil {
		if errors.Is(err, ErrDuplicateKey) {
			return nil
		}
		return err
	}
	return nil
}

// RequestLogs request_logs 账单列写入接口（billing_status / no_usage 等）
//
// 由 logging.go 或适配层实现；测试用内存实现。写失败不影响响应返回，
// 但必须能被上层记录/补偿。
type RequestLogs interface {
	// MarkBilling 写 request_logs 的账单状态列
	// status: billing_status；noUsage: no_usage；computedU: computed_cost_u；
	// chargedU: charged_u；settleAt: settle_at（零值不写）；extra: 额外审计字段
	MarkBilling(requestID string, status string, noUsage bool, computedU, chargedU int64, settleAt time.Time, extra map[string]any) error
}

// ApplyResult 执行层的可观测结果
type ApplyResult struct {
	Decision TerminalDecision
	// Executed 是否真的执行了账务动作（Settle/Release）
	Executed bool
	// Err 账务动作或标记写入失败的原因（账务失败时 errors.Is(err, ErrBillingWrite) 为真）
	Err error
	// AlreadyDone 账务动作因幂等/状态冲突未重复执行（视为成功）
	AlreadyDone bool
}

// Apply 按决策执行账务动作（薄层）：只做 Settle、Release 或什么都不做（结算失败时 hold 保持 active）。
// 账务动作失败一律包装成 ErrBillingWrite，调用方据此走「响应照常返回、由 Worker 补偿」的分支。
// now 写入 settle_at（零值仍写入，由 RequestLogs 实现决定是否落库）。
func (d TerminalDecision) Apply(holds Holds, logs RequestLogs, now time.Time) ApplyResult {
	res := ApplyResult{Decision: d}
	if d.RequestID == "" {
		res.Err = fmt.Errorf("%w: 空请求号", ErrInvalid)
		return res
	}
	if holds == nil {
		res.Err = fmt.Errorf("%w: holds 未注入", ErrBillingWrite)
		return res
	}

	switch d.Action {
	case ActionSettle:
		err := holds.Settle(d.RequestID, d.ActualU, d.Detail)
		if err != nil {
			if errors.Is(err, ErrConflict) {
				// 幂等：已结算/已释放的 hold 再结算视为已完成（重复回调场景）
				res.AlreadyDone = true
			} else {
				res.Err = fmt.Errorf("%w: %v", ErrBillingWrite, err)
				// 结算失败：hold 保持 active，request_logs.billing_status='failed'
				markQuietly(logs, d, StatusFailed, now)
				return res
			}
		} else {
			res.Executed = true
		}
		extra := map[string]any{
			"reason":           d.Reason,
			"estimated_fields": d.EstimatedFields,
		}
		if d.MarkClientDisconnect {
			extra["client_disconnect"] = true
		}
		if d.AnomalyCandidate {
			extra["anomaly_candidate"] = true
		}
		if logs != nil {
			if err := logs.MarkBilling(d.RequestID, StatusSettled, d.NoUsage,
				d.ActualU, d.ActualU, now, extra); err != nil {
				// 账单标记写失败不改变已完成的账务，只报告给调用方
				res.Err = fmt.Errorf("%w: 写账单标记失败: %v", ErrBillingWrite, err)
			}
		}
	case ActionRelease:
		err := holds.Release(d.RequestID, d.Reason)
		if err != nil {
			if errors.Is(err, ErrConflict) {
				res.AlreadyDone = true
			} else {
				res.Err = fmt.Errorf("%w: %v", ErrBillingWrite, err)
				markQuietly(logs, d, StatusFailed, now)
				return res
			}
		} else {
			res.Executed = true
		}
		extra := map[string]any{"reason": d.Reason}
		if d.MarkClientDisconnect {
			extra["client_disconnect"] = true
		}
		if logs != nil {
			if err := logs.MarkBilling(d.RequestID, StatusReleased, false,
				0, 0, now, extra); err != nil {
				res.Err = fmt.Errorf("%w: 写账单标记失败: %v", ErrBillingWrite, err)
			}
		}
	case ActionHoldFailed:
		// 结算决策失败：hold 保持 active，request_logs.billing_status='failed'，
		// 由 Worker 补偿；不阻塞响应返回。
		markQuietly(logs, d, StatusFailed, now)
	default:
		res.Err = fmt.Errorf("%w: 未知动作 %q", ErrInvalid, d.Action)
	}
	return res
}

// markQuietly 写 failed 标记（失败也不改变主流程结果，调用方通过 Err 感知账务失败）
func markQuietly(logs RequestLogs, d TerminalDecision, status string, now time.Time) {
	if logs == nil {
		return
	}
	extra := map[string]any{"reason": d.Reason}
	if d.Detail != nil {
		if msg, ok := d.Detail["error"]; ok {
			extra["error"] = msg
		}
	}
	_ = logs.MarkBilling(d.RequestID, status, d.NoUsage, d.ActualU, 0, now, extra)
}

// EstimateOutputTokens 把「已发送输出字符数」折算成输出 token 估算值。
//
// 口径与 stream_overdraft.go 的 outputTokensPerChar 一致：0.6 token/字符向上取整（宁多不少）；
// 不 import app 包的估算器，避免 billingv2 反向依赖。上游给了真实 usage.Completion 时不会走到这里。
func EstimateOutputTokens(chars int64) int64 {
	if chars <= 0 {
		return 0
	}
	// ceil(chars * 0.6) = ceil(3*chars / 5)。
	// 先用 big 范围检查（MulDiv 探一次是否溢出），再用整数 (3*chars+4)/5 向上取整。
	// 为避免 3*chars 溢出，先做除法再合并余数：chars = 5q + r → 3q + ceil(3r/5)。
	q := chars / 5
	r := chars % 5
	base, err := money.MulDiv(q, 3, 1)
	if err != nil {
		return chars
	}
	tail := (3*r + 4) / 5
	return base + tail
}
