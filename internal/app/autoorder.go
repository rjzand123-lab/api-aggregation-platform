// 自动模式的三段顺序（2026-12-08）。
//
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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

// hasNonDailyPackage 有「非每日」的可用额度包（购买/赠送）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) hasNonDailyPackage(userID int) bool {
	return a.hasPackageAt(userID, a.BillingIsPeak(nil), false)
}

// hasNonDailyPackageForTier 有覆盖指定档位的非每日可用额度包
func (a *App) hasNonDailyPackageForTier(userID, tier int) bool {
	return a.hasPackageAtTier(userID, a.BillingIsPeak(nil), false, tier)
}

// hasDailyPackage 有可用的每日免费额度
func (a *App) hasDailyPackage(userID int) bool {
	return a.hasPackageAt(userID, a.BillingIsPeak(nil), true)
}

// hasDailyPackageForTier 有覆盖指定档位的每日免费额度
func (a *App) hasDailyPackageForTier(userID, tier int) bool {
	return a.hasPackageAtTier(userID, a.BillingIsPeak(nil), true, tier)
}

// hasPackageAt 某时刻、某类批次是否可用（按时段过滤谷价版）
func (a *App) hasPackageAt(userID int, peak bool, daily bool) bool {
	return a.hasPackageAtTier(userID, peak, daily, -1)
}

// hasPackageAtTier 某时刻、某类批次是否覆盖指定档位（tier<0 表示不限档位）
func (a *App) hasPackageAtTier(userID int, peak bool, daily bool, tier int) bool {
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
		if tier >= 0 && !grantCoversTier(g, tier) {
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
	return a.stageUsableForTier(c, stage, keyTierOf(c))
}

// stageUsableForTier 该段能否支付指定档位的这一笔
//
//	购买包：有覆盖该档位、剩余且当前时段允许的非每日包
//	按量付费：余额 > 0（余额不足时不该挡住后面的免费额度）
//	每日免费额度：有覆盖该档位且有余量的当日额度
func (a *App) stageUsableForTier(c *Client, stage string, tier int) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	switch stage {
	case StagePaid:
		return a.hasNonDailyPackageForTier(*c.UserID, tier)
	case StageBalance:
		return floatOf(c.User, "balance") > 0
	case StageDaily:
		return a.hasDailyPackageForTier(*c.UserID, tier)
	}
	return false
}

// isDailyGrant 该批次是否「每日免费额度」
//
// 详细决策记录已移入知识库与提交说明。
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
