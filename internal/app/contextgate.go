// 上下文上限的**付费闸门**（2026-12-11 需求）。
//
// 数字不是「上游真实窗口」，是本站自己设的闸门：免费 256K 防白嫖、
// 付费默认 500K（可调高到 1M）；闸门只在比真实窗口更小时生效，
// 用途是防止用户把上游打爆，不压小上游本来支持得更好的模型。
package app

import (
	"fmt"
	"strings"
)

const (
	// CtxGateFreeTokens 免费用户（只持有免费额度、没花过钱）的输入上限
	CtxGateFreeTokens = 256 * 1024
	// CtxGatePaidTokens 付费用户默认输入上限
	CtxGatePaidTokens = 500 * 1024
	// CtxGatePaidMaxTokens 付费用户可调到的上限（1M）
	//
	// 这个值有风险，所以文案里必须说清：设到 1M 可能用不了，
	// 是上游的问题不是本站的。需求原话见文件头。
	CtxGatePaidMaxTokens = 1024 * 1024
)

// SettingCtxGatePaidTokens 付费用户的输入上限（后台可调）
//
// 取值范围 CtxGatePaidTokens..CtxGatePaidMaxTokens，默认 500K。
// 免费档不给可调——它的目的就是防白嫖，可调等于没设。
const SettingCtxGatePaidTokens = "ctx_gate_paid_tokens"

// CtxGate 一次请求的闸门判定结果
type CtxGate struct {
	// Limit 本请求允许的输入 token 上限
	Limit int
	// Free 是否为免费用户（文案与后台展示用）
	Free bool
	// FromSetting 付费上限是否来自后台设置（而非默认值）
	FromSetting bool
}

// PaidTokensLimit 付费档当前生效的上限（读后台设置，越界回落默认）
func (a *App) PaidTokensLimit() (int, bool) {
	raw := strings.TrimSpace(a.SettingGet(SettingCtxGatePaidTokens, ""))
	if raw == "" {
		return CtxGatePaidTokens, false
	}
	n, ok := toIntStrict(raw)
	if !ok {
		return CtxGatePaidTokens, false
	}
	// 越界一律回落默认，不夹紧：夹紧会让「管理员填了 5M」静默变成 1M，
	// 与「填错了」表现相同却更难发现。回落默认至少是需求给的基线。
	if n < CtxGatePaidTokens || n > CtxGatePaidMaxTokens {
		return CtxGatePaidTokens, false
	}
	return n, true
}

// CtxGateFor 判定本次请求的输入上限
//
// free 由调用方给出（见 Client 的上下文闸门判定），这里只做纯映射，
// 便于单测不依赖 DB。
func (a *App) CtxGateFor(free bool) CtxGate {
	if free {
		return CtxGate{Limit: CtxGateFreeTokens, Free: true}
	}
	limit, fromSetting := a.PaidTokensLimit()
	return CtxGate{Limit: limit, Free: false, FromSetting: fromSetting}
}

// ctxGateExceeded 闸门拒绝文案
//
// 要求（需求原话）：「直接拒绝，并且告诉原因，让他自己去设置。」
// 所以文案必须同时给出：现在多少、上限多少、为什么有这个上限、
// 他该怎么改。不出现源名/密钥/上游真名。
func ctxGateExceeded(est int, gate CtxGate) string {
	who := "免费额度"
	how := "如需更长输入，请购买额度包或充值余额后使用（付费档上限为 " +
		fmtTokenK(CtxGatePaidTokens) + "，可调至 " + fmtTokenK(CtxGatePaidMaxTokens) + "）。"
	if !gate.Free {
		who = "付费档"
		how = "如确需更长输入，请联系管理员在后台把付费档上限调高（最高 " +
			fmtTokenK(CtxGatePaidMaxTokens) + "，但设到该值可能因上游限制而无法使用，非本站问题）。"
	}
	return fmt.Sprintf(
		"请求上下文约 %s token，超过%s允许的输入上限 %s token。"+
			"该上限是本站为保护上游稳定性设置的分级限制，不是模型本身的能力。"+
			"请缩短对话历史或减少粘贴内容后重试；%s",
		fmtTokenK(est), who, fmtTokenK(gate.Limit), how)
}

// fmtTokenK 把 token 数写成易读的 K/M 形式
func fmtTokenK(n int) string {
	if n >= 1024*1024 && n%(1024*1024) == 0 {
		return Itoa(n/(1024*1024)) + "M"
	}
	if n >= 1024 && n%1024 == 0 {
		return Itoa(n/1024) + "K"
	}
	return Itoa(n)
}

// CtxGateForClient 判定某次请求是否属于「免费白嫖」档
//
// 判据：① 手动按量付费 → 付费；② 有 kind=paid 额度包 → 付费；
// ③ 其它（含什么都没有）→ 免费。超级密钥（无 UserID）按付费算。
func (a *App) CtxGateForClient(c *Client) CtxGate {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return a.CtxGateFor(false)
	}
	// ① 手动按量付费
	if forced, ok := forcedChannel(c.BillingMode); ok && forced == ChannelBalance {
		return a.CtxGateFor(false)
	}
	// ② 有付费包
	gs := a.UserGrantSet(*c.UserID)
	if gs != nil && !gs.OnlyFreeTier(a.Now()) {
		return a.CtxGateFor(false)
	}
	return a.CtxGateFor(true)
}

// CtxGateReject 闸门判定：超限返回拒绝文案，未超返回空串
//
// 与 CtxApply 分工：CtxApply 管模型窗口的真实上限，本函数管本站分级闸门；
// 两者独立生效，先过闸门再过窗口（闸门更严先拒，窗口更严交给 CtxApply）。
func (a *App) CtxGateReject(body map[string]any, gate CtxGate) string {
	if gate.Limit <= 0 {
		return ""
	}
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return ""
	}
	est := int(EstimateTokens(EstimateInput{
		Model:    strOf(body, "model"),
		Messages: msgs,
		Tools:    body["tools"],
	}).Total)
	// 严格模式：**估算超过上限就拒**，不留余量（宁可误杀，不放漏）；
	// 估算有误差的代价由拒绝文案写清「当前多少、上限多少、怎么解锁」缓解。
	if est <= gate.Limit {
		return ""
	}
	return ctxGateExceeded(est, gate)
}
