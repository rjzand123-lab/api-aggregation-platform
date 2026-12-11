// 自动模式的三段顺序（2026-12-08）。
//
// 需求原话：「这个顺序让他们自己去选择，用户自己去选择，默认情况下是先用购买
// 额度包，用完了之后直接使用密钥的单选，最后再去使用每天送的免费额度，
// 默认情况下是这个顺序，但是用户自己可以去更改顺序」。
//
// 三段：
//
//	paid     已购买的额度包（含管理员赠送的非每日包）
//	balance  按量付费（按密钥勾选的档位，从余额扣钱）
//	daily    每天送的免费额度（只覆盖初级档）
//
// 顺序直接决定「先花谁的钱」，所以解析必须收敛成**恰好三段**：脏值/缺段
// 会让某一段彻底不可达（用户以为在用免费额度，其实一直在扣余额）。
package app

import (
	"strings"

	"aiapigo/internal/app/usergrant"
)

// ---------------------------------------------------------------- 自动模式顺序

// 自动模式的三段（用户可调顺序，默认 购买包 → 按量付费 → 每日免费额度）
const (
	// StagePaid 已购买的额度包（含管理员赠送的非每日包）
	StagePaid = "paid"
	// StageBalance 按量付费（按密钥勾选的档位，从余额扣钱）
	StageBalance = "balance"
	// StageDaily 每天送的免费额度（只覆盖初级档）
	StageDaily = "daily"
)

// DefaultAutoOrder 自动模式的默认顺序
//
// 需求原话：「默认情况下是先用购买额度包，用完了之后直接使用密钥的单选，
// 最后再去使用每天送的免费额度……但是用户自己可以去更改顺序」。
const DefaultAutoOrder = StagePaid + "," + StageBalance + "," + StageDaily

// AutoOrderOf 读密钥的自动模式顺序（逗号分隔）；列缺失/脏数据回落默认顺序
//
// 解析规则（必须收敛成恰好三段）：
//   - 只认 known 的三个词，未知词丢弃
//   - 重复的只保留第一次出现的位置
//   - 缺的段按默认顺序补到末尾
//
// 为什么要这么严：顺序直接决定「先花谁的钱」，脏值解析成半截会让
// 某一段彻底不可达（用户以为自己在用免费额度，其实一直在扣余额）。
func AutoOrderOf(key map[string]any) []string {
	raw := ""
	if key != nil {
		if v, ok := key["auto_order"]; ok && v != nil {
			raw = strOf(map[string]any{"v": v}, "v")
		}
	}
	return parseAutoOrder(raw)
}

// parseAutoOrder 纯函数版（便于单测）
func parseAutoOrder(raw string) []string {
	known := []string{StagePaid, StageBalance, StageDaily}
	seen := map[string]bool{}
	out := make([]string, 0, 3)
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" || !isKnownStage(p) || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, k := range known {
		if !seen[k] {
			out = append(out, k)
		}
	}
	return out[:3]
}

func isKnownStage(s string) bool {
	return s == StagePaid || s == StageBalance || s == StageDaily
}

// NormalizeAutoOrder 入参钳位（保存接口用）：解析后序列化回库
func NormalizeAutoOrder(raw string) string {
	return strings.Join(parseAutoOrder(raw), ",")
}

// hasNonDailyPackage 有「非每日」的可用额度包（购买/赠送）
//
// 时段感知（2026-12-11）：高峰时段谷价版批次（PeakNone）不算可用，
// 否则自动模式会优先选「购买包」段 → 余额门放行 → 扣减时谷价包被夹到
// 0 → 全部用量变 Leftover 白送（漏钱，完整推理见 billingchannel.go 的
// hasUsablePackageAt 注释）。skipped 的谷价包让这一段自然落到后面的段。
func (a *App) hasNonDailyPackage(userID int) bool {
	return a.hasPackageAt(userID, a.BillingIsPeak(nil), false)
}

// hasDailyPackage 有可用的每日免费额度
func (a *App) hasDailyPackage(userID int) bool {
	return a.hasPackageAt(userID, a.BillingIsPeak(nil), true)
}

// hasPackageAt 某时刻、某类批次是否可用（按时段过滤谷价版）
func (a *App) hasPackageAt(userID int, peak bool, daily bool) bool {
	if userID <= 0 {
		return false
	}
	for _, g := range a.UserGrantSet(userID).Active(a.Now()) {
		if g == nil || isDailyGrant(g) != daily {
			continue
		}
		if peak && g.PeakMode() == usergrant.PeakNone {
			continue
		}
		return true
	}
	return false
}

// autoStageChannel 自动模式下某一段可用时对应的通道
func autoStageChannel(stage string) BillingChannel {
	if stage == StageBalance {
		return ChannelBalance
	}
	return ChannelTokenPlan // 购买包与每日免费额度都从包扣
}

// stageUsable 该段「这一笔付不付得起」
//
//	购买包：有非每日可用包
//	按量付费：余额 > 0（余额不足时不该挡住后面的免费额度）
//	每日免费额度：有当日额度
func (a *App) stageUsable(c *Client, stage string) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	switch stage {
	case StagePaid:
		return a.hasNonDailyPackage(*c.UserID)
	case StageBalance:
		return floatOf(c.User, "balance") > 0
	case StageDaily:
		return a.hasDailyPackage(*c.UserID)
	}
	return false
}

// isDailyGrant 该批次是否「每日免费额度」
//
// 两种存法都要认：2026-12-05 起 kind=daily；更早的是 kind=gift，
// 靠 remark 前缀 free-daily: 区分（见 freedaily.go 的 FreeDailyGranted）。
// 只认 kind=daily 会让存量用户的「有没有免费额度」判不出来 ——
// 结果是免费用户被当成「没有任何包」，所有请求直接落到余额被拒。
func isDailyGrant(g *usergrant.Grant) bool {
	if g == nil {
		return false
	}
	if usergrant.NormalizeGrantKind(g.Kind) == usergrant.GrantKindDaily {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(g.Remark), "free-daily:")
}

// JoinAutoOrder 序列化顺序（落库的唯一格式）
//
// 入参可能来自 AutoOrderOf（已是三段），也可能来自接口字符串；这里统一再收敛
// 一次，保证库里永远只有「paid,balance,daily」这一类恰好三段的写法。
func JoinAutoOrder(order []string) string {
	return strings.Join(parseAutoOrder(strings.Join(order, ",")), ",")
}
