// 峰时额度的执行侧：把「峰时最多用一半」与「谷价版峰时完全不能用」落到扣减上。
//
// ## 为什么单独成文件
//
// 判定（PeakMode / PeakRemain）在 grant.go 里是纯计算；这里负责把它
// 接进两条扣减路径（合计池 / 分项包）并负责写 token_used_peak。
// 两者改动频率不同：判定随产品口径变，写入随表结构变。
//
// ## 三个版本三种峰时策略（2026-12-11 从两档扩成三档）
//
//	全峰版（备注无版本标记）  → 不限：本来就按全峰成本定价
//	均衡版（备注「峰谷各半版」）→ 峰时最多用一半：按峰谷各半成本定价
//	谷价版（备注「谷价版」）  → 峰时完全不能用：按全谷价成本定价
//
// ## 为什么要「夹住」而不是「拒绝」
//
// 峰时额度用完后，正确的行为是**这次调用只从谷时预算里扣**——但谷时预算
// 与峰时预算共用同一个 token_limit（只是峰时另有 50% 上限），所以没有
// 「谷时专属余额」可扣。真实语义是：
//
//	峰时用量 <= 一半  → 允许扣
//	峰时用量已满一半  → 这一份包不再为峰时调用买单（剩余量转由后面的
//	                    批次或余额通道处理）
//
// 也就是说「夹住」= 把这一份包在本次可贡献的量压到 0，让调用方自然地
// 落到下一份包。这样既不会打断请求（额度耗尽不阻断请求是本项目的一贯
// 口径），也不会突破成本假设。
// 谷价版峰时被夹到 0 也是同一个机制：users 只有谷价包时，
// 余额门（BillingGate）会先按「峰时谷价包不可用」给出拒绝或转余额
// （见 billing_part3.go），所以走到这里被夹到 0 的是**多份包并存时**
// 的兜底，不会出现「全部夹 0 还放行」的窗口。
//
// ## 判据必须与 app/planversion.go 的版本标记一致
//
// usergrant 不能 import app（循环依赖），所以这里的版本子串只能再写一份。
// 与 app/planversion.go 的 versionMarkBalanced / versionMarkValley 逐字一致；
// 加版本标记时两边必须同步（测试会盯住三态行为）。
package usergrant

import (
	"log"
	"strings"
	"sync/atomic"

	"aiapigo/internal/mydb"
)

// 版本子串（必须与 app/planversion.go 的 versionMark* 逐字一致；加版本两边同步）
const (
	remarkBalanced = "峰谷各半版"
	remarkValley   = "谷价版"
)

// PeakMode 本份额度在峰时的可用策略
type PeakMode int

const (
	// PeakUnlimited 不限：全峰版 / 无版本标记的赠送包 / 不限量包
	PeakUnlimited PeakMode = iota
	// PeakHalf 峰时最多用一半：均衡版
	PeakHalf
	// PeakNone 峰时完全不能用：谷价版
	PeakNone
)

// PeakMode 该批次的峰时策略
//
// 判据与标定基准同源（都看备注里的版本标记）：只有按「峰谷各半」定过价的
// 包才需要「一半」约束、只有按「谷价」定过价的包才需要「零」约束。
// 若按备注判，卖全峰版的用户会被无故砍额度；若按「有没有配谷价」判，
// 则所有包都被砍——两种都会造成真实投诉。
//
// 谷价版必须**优先于**均衡版判断：若备注同时含两个标记（管理员写备注时
// 很容易把新版本并进旧的模板串里），均衡版优先会把它放宽成「峰时能用
// 一半」，直接破坏谷价版的成本假设。方向上一律向「更严」收敛。
//
// 备注为空（管理员手工发的赠送包、日额度）一律不限：它们没有按任何
// 版本定价，加了约束等于凭空空砍额度。
func (g *Grant) PeakMode() PeakMode {
	if g == nil || g.TokenLimit <= 0 {
		return PeakUnlimited
	}
	if strings.Contains(g.Remark, remarkValley) {
		return PeakNone
	}
	if strings.Contains(g.Remark, remarkBalanced) {
		return PeakHalf
	}
	return PeakUnlimited
}

// PeakCapped 本份额度是否受「峰时不超过一半」约束（仅均衡版）
//
// 保留给既有调用点（hasUsablePackageAt 用的判据）——是否受限是
// PeakMode 的特例，扩成三档后只有均衡版属于「受限但还能用一半」。
func (g *Grant) PeakCapped() bool {
	return g.PeakMode() == PeakHalf
}

// PeakRemain 峰时还能用多少额度（PeakUnlimited 返回 0 表示不限）
//
// 上限是「本份额度的一半」而不是「一半减去已用总量」：均衡版包的成本假设
// 就是峰谷各占一半，峰时额度用满时谷时额度必然还剩一半——这正是
// 「谷可以大于 50%」的含义。
//
// 谷价版（PeakNone）也返回 0：它连「一半」都没有，整个包在峰时不可用，
// 调用方（peakClamp）在 PeakNone 分支直接返回 0，不经过这里。
func (g *Grant) PeakRemain() int64 {
	if !g.PeakCapped() {
		return 0
	}
	cap := g.TokenLimit / 2
	rem := cap - g.TokenUsedPeak
	if rem < 0 {
		return 0
	}
	return rem
}

// peakColState token_used_peak 列是否存在（进程内记住，与 order_no 同一范式）
//
// 迁移是「单条失败仅告警、不阻断启动」，线上一定存在「代码已是新版、
// 列还没加上」的窗口。那个窗口里若无条件写这一列，UPDATE 会报 1054，
// 而扣减事务会因此整体回滚 —— 表现是**所有人调用全部失败**。
// 所以先试一次，失败就记住并跳过峰值记账（降级方向：约束暂时不生效，
// 但扣减与计费照常）。
const (
	peakColUnknown int32 = 0
	peakColExists  int32 = 1
	peakColMissing int32 = 2
)

var peakColState atomic.Int32

// peakClamp 本次从该批次最多能扣多少（peak=false 时原样返回 take）
//
// take 是该批次按 token_limit 算出的可扣量；峰时再按 PeakMode 收缩：
//
//	PeakUnlimited → 原样
//	PeakHalf      → 与「一半额度减去已用峰时量」取小
//	PeakNone      → 0（谷价版峰时一分都不扣）
func peakClamp(g *Grant, take int64, peak bool) int64 {
	if !peak || take <= 0 || g == nil || g.PeakMode() == PeakUnlimited {
		return take
	}
	if g.PeakMode() == PeakNone {
		return 0
	}
	if rem := g.PeakRemain(); take > rem {
		return rem
	}
	return take
}

// clampPartsPeak 分项包的三项按峰时上限等比压小
//
// ## 为什么要等比而不是逐项夹
//
// 三项额度之和就是这一份包的总量（mirrorLimit 的镜像）。若只夹其中一项
// （比如只夹输出），输入项照常扣，总扣减量仍然会突破「一半」的上限，
// 而成本恰恰由三项总量决定。等比压小保证「本次从本批扣掉的总量」不超
// 剩余峰时预算，同时保持三项之间的比例不变（展示层的三项已用仍然自洽）。
//
// 谷价版（PeakNone）峰时直接三项全 0：它连「一半」都没有，整个包在峰时
// 不可用——想突破只能是「峰时按 PeakHalf 算了一部分」那种放宽方向。
func clampPartsPeak(g *Grant, hit, miss, out int64, peak bool) (int64, int64, int64) {
	if !peak || g == nil || g.PeakMode() == PeakUnlimited {
		return hit, miss, out
	}
	if g.PeakMode() == PeakNone {
		return 0, 0, 0
	}
	total := hit + miss + out
	if total <= 0 {
		return 0, 0, 0
	}
	rem := g.PeakRemain()
	if rem >= total {
		return hit, miss, out
	}
	if rem <= 0 {
		return 0, 0, 0
	}
	// 按比例缩放并保证三项之和不超 rem：先各自取整，再把舍入多出来的
	// 那一点从最大项里扣掉。否则三项各自向下取整后之和仍可能略大于 rem
	// （三项都非零时最多差 2），上限会被悄悄突破。
	nHit := hit * rem / total
	nMiss := miss * rem / total
	nOut := out * rem / total
	over := nHit + nMiss + nOut - rem
	for over > 0 {
		switch {
		case nOut > 0:
			nOut--
		case nMiss > 0:
			nMiss--
		default:
			nHit--
		}
		over--
	}
	return nHit, nMiss, nOut
}

// addPeakUsed 在扣减事务内累加峰时已用量
//
// 列不存在时（迁移窗口）记一次并跳过：宁可约束暂时不生效，也不能让
// 整个扣减事务回滚——那等于全站调用失败。
func addPeakUsed(tx *mydb.Tx, g *Grant, take int64) {
	if take <= 0 || g == nil || peakColState.Load() == peakColMissing {
		return
	}
	_, _, err := tx.Exec(
		"UPDATE user_extra_grant_batches SET token_used_peak = token_used_peak + ? WHERE id = ?",
		take, g.ID)
	if err != nil {
		if isUnknownColumnErr(err) {
			if peakColState.Swap(peakColMissing) != peakColMissing {
				log.Printf("[grant] token_used_peak 列不存在，峰时额度记账已降级（请重启完成迁移）")
			}
			return
		}
		log.Printf("[grant] 峰时额度记账失败 batch=%d take=%d: %v", g.ID, take, err)
		return
	}
	peakColState.Store(peakColExists)
	// 同步内存快照：同一次扣减里可能连续命中同一批次的多个分项，
	// 不回写会让后续判定仍按「峰时未用」算，从而突破上限。
	g.TokenUsedPeak += take
}
