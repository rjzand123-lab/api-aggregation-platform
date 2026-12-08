// 违规封禁的退款口径（2026-12-08，需求方选定「保守合规版」A）。
//
// ## 政策原文（与 user-refund-rules.js 第六/七节逐字一致）
//
//	违规封禁后：已消耗的额度不退；未消耗的付费额度仍可退，
//	另按「未用余额」收取 20% 违约金。
//
// ## 为什么不能写「一律不退」
//
// 用户付的钱在账上是预付款。《民法典》第 566 条：合同解除后尚未履行的
// 终止履行，已经履行的按情况恢复原状或赔偿——即「没用掉的余额原则上要退」。
// 想把没用掉的也扣掉，法律上的名字是**违约金**：《民法典》第 585 条第 2 款
// 规定约定的违约金过分高于实际损失的，法院可以适当减少。
//
// 而本项目的实际损失通常只有「违规那几次调用的上游成本」（几毛到几块），
// 用没收几百上千元余额来对应，几乎必然被认定过高。
//
// 再加上《民法典》第 497 条与《合同行政监督管理办法》第 7/8 条：
// 「违规即概不退款」属无效格式条款，罚则见《消保条例》第 50 条
// （最高 30 万元 + 情节严重停业整顿）。
//
// 所以口径定成：**退未用部分，扣一笔与损失相当、事先公示的违约金**。
// 20% 这个数取在「明显低于实际处罚风险」的一侧，属于行业常见量级。
package app

import (
	"math"
	"strings"
)

// 设置项：违规封禁时从可退金额里扣多少（百分数，0 = 不扣）
//
// 为什么做成配置而不是常量：违约金比例是**合同条款**，改它要同步改
// user-refund-rules.js 的正文与版本号。做成 settings 键后，管理员改比例
// 不用重新发版；但代码不去自动改文案——两者不一致时必须先改文案。
const SettingRefundViolationPct = "refund_violation_pct"

// 默认违约金比例（20%）
//
// 为什么是 20% 而不是更高：民法典第 585 条的司法口径是「过分高于损失」
// 才调减，实务中常用 30% 作为参考线。取 20% 留出余量——即便法院认为
// 「损失只有几块钱」，20% 也不至于被整体认定无效。
const defaultRefundViolationPct = 20

// RefundViolationPct 当前配置的违约金比例（百分数，钳在 0~30）
//
// 上限 30 是硬约束，不是建议：超过这个量级就落入民法典第 585 条
// 「过分高于损失」的高风险区，而且与条款里公示的比例不符时还要担责。
func (a *App) RefundViolationPct() int {
	n := a.SettingInt(SettingRefundViolationPct, defaultRefundViolationPct)
	if n < 0 {
		return 0
	}
	if n > 30 {
		return 30
	}
	return n
}

// RefundViolationPenaltyFen 违约金金额（分）
//
// base 是**未用余额**（= 可退金额），不是实付金额：违约金只针对
// 「他还没花掉的那部分」，对已经消耗掉的钱再收一次违约金属于重复收费。
func RefundViolationPenaltyFen(base int, pct int) int {
	if base <= 0 || pct <= 0 {
		return 0
	}
	if pct > 30 {
		pct = 30
	}
	return int(math.Round(float64(base) * float64(pct) / 100))
}

// RefundViolationNetFen 违规封禁时实际可退金额（扣掉违约金后）
//
// 返回 (净退款额, 违约金)。两者都可能是 0：
//   - 未用余额本来就是 0（额度用完/过期）→ 都返回 0，退款申请应直接拒绝
//   - 违约金比例配成 0（管理员关闭）→ 净退款额 = 未用余额
func RefundViolationNetFen(refundableFen, pct int) (net, penalty int) {
	if refundableFen <= 0 {
		return 0, 0
	}
	penalty = RefundViolationPenaltyFen(refundableFen, pct)
	net = refundableFen - penalty
	if net < 0 {
		net = 0
	}
	return net, penalty
}

// 封禁原因类别（写进 pay_refunds.reason / 审核备注，作为「按违规口径处理」的依据）
const (
	// RefundViolationContent 内容安全检测命中（人机恋 / 破甲 / 违法内容）
	RefundViolationContent = "内容安全检测命中"
)

// RefundIsViolationBan 该退款申请是否应按「违规封禁」口径折算
//
// ## 判据为什么看用户状态 + 原因关键字
//
// 系统里没有「封禁理由」这一列（users 表只有 enabled 0/1），而退款单的
// reason 是用户自己填的（他当然不会写「我违规了」）。所以判据取两个来源：
//
//	① 该用户当前 enabled=0（被封禁）
//	② 审核人备注里显式写了违规类别
//
// 任一成立即按违规口径提示审核人。**最终决定权仍在人**：这个函数只影响
// 「审核界面给出的建议金额」，不会自动少退——钱的事不能让代码替人拍板
// （与 refund_review.go 的既有原则一致）。
func (a *App) RefundIsViolationBan(userID int, auditRemark string) bool {
	if strings.Contains(auditRemark, RefundViolationContent) || strings.Contains(auditRemark, "违规") {
		return true
	}
	if userID <= 0 || a.DB == nil {
		return false
	}
	// 2026-12-09 起内容安全命中不再封账号，改为只暂停 API 权限；
	// 因此「违规」判据必须同时看 api_bans，否则退款审核会漏掉新口径。
	if a.APIBanActive(userID) {
		return true
	}
	row, err := a.DB.QueryRow("SELECT enabled FROM users WHERE id = ? LIMIT 1", userID)
	if err != nil || row == nil {
		return false
	}
	return intOf(row, "enabled") != 1
}
