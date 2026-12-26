// 崩溃恢复：扫描过期 active hold，有最终用量/请求日志则结算，否则释放（p6 §4.2、§6.2「过期恢复」）。
// 规则：预扣后未写 request_logs → 无用量无日志，释放预扣；预扣后 request_logs 已写却未 Settle → 按 §4.2 决策结算
// （含估算与 no_usage 标记）。只处理「过期」的 active hold（lease_until 与 expires_at 都过期；lease_until=0 表示无租约，
// 只看 expires_at）。每笔处理不了的 hold 记入 Failed 并带原因，绝不静默吞掉。扫描/执行分离：PlanRecovery(candidate, now)
// 纯函数给计划，RecoverExpired(RecoveryHolds, now) 执行。详见 ADR 0006 §6。
package billingv2

import (
	"errors"
	"fmt"
	"time"
)

// HeldRecoveryCandidate 一笔过期 active hold 及其关联的请求日志终态视图
//
// 由扫描查询（RecoverStore.ListExpiredActive）一次性带出，避免 N+1 查询。
type HeldRecoveryCandidate struct {
	Hold *Hold
	// Terminal 请求日志里记录的最终终态（没有日志/没有终态则为空）
	Terminal TerminalObservation
}

// TerminalObservation 恢复时可从 request_logs 读到的终态信息（没有则零值）
type TerminalObservation struct {
	// Found request_logs 是否存在该请求的记录
	Found bool
	// Success 请求是否成功
	Success bool
	// Usage 日志里的用量（prompt/completion/cached；HasUsage 依记录判断）
	Usage Usage
	// OutputChars 日志记录的已发送输出字符数（流式断开/中断估算用）
	OutputChars int64
	// Estimate 日志里保存的估算 token（阶段 5 估算器落库的 est_* 列）
	Estimate Estimate
	// Price 价格快照（price_snapshot_id 对应的快照；缺快照时为零值）
	Price PriceSnapshot
	// PriceSnapshotMissing 价格快照缺失（对账异常候选，结算按 0 记并上报）
	PriceSnapshotMissing bool
}

// RecoveryAction 恢复决策动作
type RecoveryAction string

const (
	// RecoverySettle 有最终用量/日志 → 结算
	RecoverySettle RecoveryAction = "recover_settle"
	// RecoveryRelease 无用量/无日志 → 释放
	RecoveryRelease RecoveryAction = "recover_release"
	// RecoverySkip 未过期或非 active → 不处理
	RecoverySkip RecoveryAction = "skip"
)

// RecoveryPlan 单笔 hold 的恢复计划
type RecoveryPlan struct {
	RequestID string
	Action    RecoveryAction
	// Decision 结算/释放的终态决策（Action 为其映射）
	Decision TerminalDecision
	// Reason 跳过或处理原因（审计/失败报告用）
	Reason string
}

// HoldExpired 判断 hold 是否已过期：有设置的时间都过期才算，
// 任一未过期说明仍可能有活跃处理者在租约内。
//
// 0 值视为「未设置」：expires_at=0 不参与判断；lease_until=0 表示无租约
// （只看 expires_at）。两者都未设置则永不过期（不处理，交给对账）。
func HoldExpired(h *Hold, now time.Time) bool {
	if h == nil {
		return false
	}
	n := now.Unix()
	hasExpiry := h.ExpiresAt > 0
	hasLease := h.LeaseUntil > 0
	if !hasExpiry && !hasLease {
		return false
	}
	if hasLease && h.LeaseUntil > n {
		return false
	}
	if hasExpiry && h.ExpiresAt > n {
		return false
	}
	return true
}

// PlanRecovery 纯函数：给定一笔过期 active hold 与其观察到的终态，给出恢复计划。
//
// 判定顺序：1) 非 active 或未过期 → Skip；2) 有请求日志终态（Found=true）→ 走 DecideTerminal 的终态决策
// （估算标记照常）；3) 无日志：有 usage → 视为正常完成结算；完全没有用量信息 → 释放（请求还在途中就崩了）。
func PlanRecovery(c HeldRecoveryCandidate, now time.Time) RecoveryPlan {
	p := RecoveryPlan{RequestID: ""}
	h := c.Hold
	if h == nil {
		p.Action = RecoverySkip
		p.Reason = "hold 为空"
		return p
	}
	p.RequestID = h.RequestID
	if h.Status != HoldActive {
		p.Action = RecoverySkip
		p.Reason = "非 active 状态: " + h.Status
		return p
	}
	if !HoldExpired(h, now) {
		p.Action = RecoverySkip
		p.Reason = "未过期"
		return p
	}

	obs := c.Terminal
	// 没有日志记录但确实没产生内容 → 释放
	hasUsage := obs.Usage.HasUsage || obs.Usage.Completion > 0 || obs.Usage.Prompt > 0
	if !obs.Found && !hasUsage {
		p.Action = RecoveryRelease
		p.Decision = TerminalDecision{
			Action:        ActionRelease,
			RequestID:     h.RequestID,
			Reason:        ReasonRecovered,
			BillingStatus: StatusReleased,
			Detail:        map[string]any{"reason": ReasonRecovered, "source": "recover"},
		}
		p.Reason = "无请求日志与用量，释放预扣"
		return p
	}

	// 有日志或有 usage：按 §4.2 终态规则决策。未知/缺终态时：
	// 成功日志视为正常完成；失败且有输出按上游中断；否则按超时处理。
	kind := KindCompleted
	switch {
	case obs.Found && !obs.Success:
		if obs.OutputChars > 0 || obs.Usage.Completion > 0 {
			kind = KindUpstreamAborted
		} else {
			kind = KindUpstreamFailed
		}
	case !obs.Found && hasUsage:
		kind = KindCompleted
	}

	dec := DecideTerminal(TerminalInput{
		RequestID:   h.RequestID,
		Kind:        kind,
		Stream:      obs.OutputChars > 0,
		Usage:       obs.Usage,
		OutputChars: obs.OutputChars,
		Estimate:    obs.Estimate,
		Price:       obs.Price,
		HoldAmountU: h.AmountU,
	})
	dec.Reason = ReasonRecovered
	dec.Detail["source"] = "recover"
	if obs.PriceSnapshotMissing {
		dec.Detail["price_snapshot_missing"] = true
	}
	switch dec.Action {
	case ActionSettle:
		p.Action = RecoverySettle
		p.Reason = "按终态决策结算"
	case ActionRelease:
		p.Action = RecoveryRelease
		p.Reason = "按终态决策释放"
	default:
		// 决策失败（如计价溢出）：不当成功，记为跳过并上报失败原因
		p.Action = RecoverySkip
		p.Reason = "决策失败: " + dec.Reason
	}
	p.Decision = dec
	return p
}

// RecoveryFailure 恢复失败的一笔（不静默吞掉）
type RecoveryFailure struct {
	RequestID string
	Reason    string
	Err       error
}

// RecoveryStats 恢复处理统计
type RecoveryStats struct {
	// Scanned 扫描到的过期 active hold 数
	Scanned int
	// Settled 已按终态决策结算的笔数
	Settled int
	// Released 已释放的笔数
	Released int
	// Skipped 跳过（未过期/状态不符/决策失败）的笔数
	Skipped int
	// Failed 执行失败的笔数（已记入 Failures）
	Failed int
	// Failures 每笔失败的请求号与原因
	Failures []RecoveryFailure
	// NoUsageSettled 结算中按估算（无 Usage）的笔数（对账观测用）
	NoUsageSettled int
}

// RecoveryHolds 恢复层依赖的账务面：列出过期 active hold + 执行终态决策。
//
// Holds 已提供 Get/Settle/Release；扫描列出过期 hold 需要数据库查询，
// 因此单独抽出，由 Store 上的 RecoverStore 或测试实现提供。
type RecoveryHolds interface {
	Holds
	// ListExpiredActive 列出 now 时刻已过期的 active hold 及其终态观测。
	// 实现可以是 SQL（WHERE status='active' AND ...），也可以是内存过滤。
	ListExpiredActive(now time.Time) ([]HeldRecoveryCandidate, error)
}

// RecoverExpired 扫描过期 active hold 并执行恢复：有最终 Usage/请求日志
// 则结算，否则释放；返回处理统计。
//
// 单笔失败不影响其余 hold，全部失败都记入 stats.Failures（不静默吞掉）。
// 返回的 error 只表示「扫描本身失败」；单笔执行失败计入 Stats.Failed。
func RecoverExpired(h RecoveryHolds, now time.Time) (RecoveryStats, error) {
	var stats RecoveryStats
	if h == nil {
		return stats, fmt.Errorf("%w: RecoveryHolds 未注入", ErrInvalid)
	}
	cands, err := h.ListExpiredActive(now)
	if err != nil {
		return stats, fmt.Errorf("billingv2: 扫描过期 hold 失败: %w", err)
	}
	stats.Scanned = len(cands)
	for i := range cands {
		c := cands[i]
		plan := PlanRecovery(c, now)
		if plan.Action == RecoverySkip {
			stats.Skipped++
			if plan.Decision.Action == ActionHoldFailed {
				stats.Failed++
				stats.Failures = append(stats.Failures, RecoveryFailure{
					RequestID: plan.RequestID,
					Reason:    plan.Reason,
					Err:       fmt.Errorf("%w: 决策失败", ErrInvalid),
				})
			}
			continue
		}
		res := plan.Decision.Apply(h, nil, now)
		if res.Err != nil {
			stats.Failed++
			stats.Failures = append(stats.Failures, RecoveryFailure{
				RequestID: plan.RequestID,
				Reason:    plan.Reason,
				Err:       res.Err,
			})
			continue
		}
		switch plan.Action {
		case RecoverySettle:
			stats.Settled++
			if plan.Decision.NoUsage {
				stats.NoUsageSettled++
			}
		case RecoveryRelease:
			stats.Released++
		}
	}
	return stats, nil
}

// VerifyNoOrphanActive 校验恢复后是否仍存在过期的 active hold（验收「无孤
// hold」）；返回剩余数量与该数量本身（>0 即未达标，调用方应告警而非忽略）。
func VerifyNoOrphanActive(h RecoveryHolds, now time.Time) (int, error) {
	if h == nil {
		return 0, fmt.Errorf("%w: RecoveryHolds 未注入", ErrInvalid)
	}
	cands, err := h.ListExpiredActive(now)
	if err != nil {
		return 0, err
	}
	return len(cands), nil
}

// IsRecoverableError 判断错误是否值得恢复重试（编码错误/幂等冲突不算）。
func IsRecoverableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrDuplicateKey) {
		return false
	}
	return true
}
