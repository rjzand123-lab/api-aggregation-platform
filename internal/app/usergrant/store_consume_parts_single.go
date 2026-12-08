// 历史包（三项全 0）的旧口径扣减（2026-12-06 从 store_consume_parts_alloc.go 拆出）。
//
// ## 为什么单独成文件
//
// 加入「口径分歧计数」后 store_consume_parts_alloc.go 到了 239 行，再动一点
// 就破 240 死线。拆分依据是职责，不是行数凑数：
//
//	store_consume_parts_alloc.go   一次扣减里「分项包」怎么扣、扣完记什么
//	本文件                        一次扣减里「历史包」怎么扣（另一套量纲）
//
// 两条路径的量纲完全不同（分项量 vs 旧口径计费 token），混在一个文件里
// 最容易发生的事就是「顺手把这边取整规则抄到那边」—— 而本项目已经因此
// 出过一次 3.37 倍的额度偏差（见 store_consume_parts.go 文件头）。
package usergrant

import (
	"math"

	"aiapigo/internal/mydb"
)

// takeSingle 从一份**历史包**（三项全 0）里按额度 token 口径扣
//
// ## 为什么扣的是 singleNeed 而不是等价总量（2026-12-06 修）
//
// 历史包的 token_limit 是按额度 token 标定的（= prompt + completion；
// 2026-12-07 前缓存按 1/10 折算，现已取消）。用金额加权等价总量去扣
// 会让消耗速度快数倍（真实画像下），用户看到「额度数字没变但掉得快了
// 好几倍」——见 store_consume_parts.go 文件头的两套量纲推导。
//
// 所以这里扣的是调用方传进来的 singleNeed（= app.TokenPlanTokens），
// 本包不重复实现那个公式。
//
// ## 为什么计入 deducted 时要乘 total/singleNeed
//
// 两个量纲不同，而 Leftover 的基准是 total。同一次调用内部
// total/singleNeed 恒定，按比例换算后再累加，才能让
// 「全被历史包覆盖 → Leftover = 0」成立。
//
// ## 为什么按剩余比例分配三项已用
//
// 历史包没有分项账，但三列已用仍要累加 —— 否则一份历史包被扣完之后，
// 三项已用全是 0，展示层会显示「用了 0」，与 token_used 矛盾。
// 摊回三项只影响展示口径，不参与任何上限判定。
func (a *partAccum) takeSingle(tx *mydb.Tx, g *Grant, want PartUsage, peak bool) error {
	if a.singleNeed <= 0 {
		// 没有旧口径用量可分配（调用方没传）：按分项量兜底，
		// 避免历史包一分不扣。方向是「照常记账」而不是白送。
		a.singleNeed = want.Sum()
		if a.singleNeed <= 0 {
			return nil
		}
	}
	leftNeed := a.singleNeed - a.deductedOfSingle()
	if leftNeed <= 0 {
		return nil
	}
	// 剩余的分项量（用于最后摊回三项展示）
	leftHit := want.Hit - a.hit
	leftMiss := want.Miss - a.miss
	leftOut := want.Out - a.out

	if g.TokenLimit <= 0 {
		// 不限量批次：没有上限可扣，本次用量全部由它买单。
		// 调用方已把它排到最后（partOrder），所以不会抢走有限包的量。
		a.hit += leftHit
		a.miss += leftMiss
		a.out += leftOut
		a.singleConsumed += leftNeed
		a.deducted += ratioDeduct(a.total, a.singleNeed, leftNeed)
		// 快照同步（理由同上）：不限量批次没有输出上限，但防护判据
		// 用的是「已用输出 ÷ 本份额度」，分母为 0 时该判据自动不生效。
		g.TokenUsedOut += leftOut
		return nil
	}
	rem := g.TokenLimit - g.TokenUsed
	if rem <= 0 {
		return nil
	}
	take := leftNeed
	if take > rem {
		take = rem
	}
	// 峰时上限（2026-12-08）：均衡版包在峰时最多贡献一半额度。
	// 夹到 0 就跳过本批，剩余量留给后面的批次（见 peak_cap.go）。
	take = peakClamp(g, take, peak)
	if take <= 0 {
		return nil
	}
	affected, _, err := tx.Exec(
		`UPDATE user_extra_grant_batches SET token_used = token_used + ?
		 WHERE id = ? AND token_used + ? <= token_limit`, take, g.ID, take)
	if err != nil {
		return err
	}
	if affected == 0 {
		return nil
	}
	// 按剩余分项量的占比把 take 摊回三项（只影响展示，不参与判定）。
	sHit, sMiss, sOut := splitByRatio(take, PartUsage{Hit: leftHit, Miss: leftMiss, Out: leftOut})
	if _, _, err := tx.Exec(`UPDATE user_extra_grant_batches
		SET token_used_hit = token_used_hit + ?, token_used_miss = token_used_miss + ?,
		    token_used_out = token_used_out + ?
		WHERE id = ?`, sHit, sMiss, sOut, g.ID); err != nil {
		// 写失败必须上抛：静默吞掉会让 token_used 与三项已用长期不一致，
		// 而这种不一致只在展示层暴露，排查时几乎无法定位到这一次写入。
		return err
	}
	a.hit += leftHit
	a.miss += leftMiss
	a.out += leftOut
	a.singleConsumed += take
	a.deducted += ratioDeduct(a.total, a.singleNeed, take)
	// 回写内存快照：输出防护（grant_pause.go）读的是「扣减后」的已用输出，
	// 不回写就会永远差一次调用才越线。sHit/sMiss/sOut 与刚写进库的值同源，
	// 所以快照与库不会分叉。
	g.TokenUsedHit += sHit
	g.TokenUsedMiss += sMiss
	g.TokenUsedOut += sOut
	// 峰时用量与额度同事务记账（理由见 store_consume_out.go 同一处注释）
	if peak {
		addPeakUsed(tx, g, take)
	}
	return nil
}

// singleConsumed 历史包累计扣掉的旧口径量（用于算「还剩多少旧口径量可分配」）
//
// 独立字段而不是复用 deducted：deducted 是换算后的 total 量纲，
// 反推回 singleNeed 会引入二次取整误差。
func (a *partAccum) deductedOfSingle() int64 { return a.singleConsumed }

// ratioDeduct 把旧口径量按 total/singleNeed 换算成 total 量纲
//
// 两个量纲只在同一次调用内部有恒定比值，所以换算必须逐次进行；
// 取整误差上限是「批次数」个 token，对额度规模（百万级）可忽略。
func ratioDeduct(total, singleNeed, take int64) int64 {
	if singleNeed <= 0 || take <= 0 {
		return 0
	}
	if total <= 0 {
		return take
	}
	return int64(math.Round(float64(take) * float64(total) / float64(singleNeed)))
}
