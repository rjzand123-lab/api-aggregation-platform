// 峰时额度的执行侧：把「峰时最多用一半」真正落到扣减上（2026-12-08）。
//
// ## 为什么单独成文件
//
// 判定（PeakCapped / PeakRemain）在 grant.go 里是纯计算；这里负责把它
// 接进两条扣减路径（合计池 / 分项包）并负责写 token_used_peak。
// 两者改动频率不同：判定随产品口径变，写入随表结构变。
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
package usergrant

import (
	"log"
	"strings"
	"sync/atomic"

	"aiapigo/internal/mydb"
)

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
// take 是该批次按 token_limit 算出的可扣量；峰时再与「一半额度减去
// 已用峰时量」取小。
func peakClamp(g *Grant, take int64, peak bool) int64 {
	if !peak || take <= 0 || g == nil || !g.PeakCapped() {
		return take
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
func clampPartsPeak(g *Grant, hit, miss, out int64, peak bool) (int64, int64, int64) {
	if !peak || g == nil || !g.PeakCapped() {
		return hit, miss, out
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
// PeakCapped 本份额度是否受「峰时不超过一半」约束
//
// 判据与标定基准同源（都看备注里的版本标记，见 app.planVersionBalanced）：
// 只有按「峰谷各半」定过价的包才需要这条约束。若按备注判，卖全峰版的用户
// 会被无故砍掉一半峰时额度；若按「有没有配谷价」判，则所有包都被砍——
// 两种都会造成真实投诉。
//
// 备注为空（管理员手工发的赠送包、日额度）一律不受限：它们没有按
// 均衡版定价，加了约束等于凭空空砍额度。
func (g *Grant) PeakCapped() bool {
	if g == nil || g.TokenLimit <= 0 {
		return false
	}
	return strings.Contains(g.Remark, "峰谷各半版")
}

// PeakRemain 峰时还能用多少额度（不限量包/非均衡版返回 0 表示不限）
//
// 上限是「本份额度的一半」而不是「一半减去已用总量」：两版包的成本假设
// 就是峰谷各占一半，峰时额度用满时谷时额度必然还剩一半——这正是
// 「谷可以大于 50%」的含义。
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
