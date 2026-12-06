// 分项扣减的分配累加器（2026-12-06 从 store_consume_parts.go 拆出）。
//
// ## 为什么单独成文件
//
// store_consume_parts.go 在加入「分项 / 历史包两条路径」后到了 200+ 行，
// 再塞两个分配函数就会挤到 240 死线。拆分依据是职责：那边管
// **一次扣减的完整事务流程**（锁行、过滤、决定要不要扣），本文件只管
// **一轮分配里已经扣了多少**。
//
// ## 为什么用累加器而不是在循环里就地算
//
// 分项与历史包两条路径都要回答同一个问题「这一批还能吃多少」，
// 但前者按三项各自推进、后者按单列的计费 token 推进。若把累加逻辑
// 写在循环里，两条路径各写一遍「已扣多少」，两处的取整与钳制迟早不一致
// （这正是本项目反复出现的口径漂移）。
package usergrant

import (
	"math"

	"aiapigo/internal/mydb"
)

// partAccum 一轮分项扣减的累加状态
//
// ## 三个量纲同时存在，不要混（这是最容易写错的地方）
//
//	want       三项**分项量**（已乘倍率、已取整），分项包按它扣
//	total      EquivalentTokens(want)，金额加权的等价总量，Leftover 的基准
//	singleNeed 旧口径的计费 token 数，历史包按它扣
//	deducted   已扣的 total 量纲量（历史包那一项按比例换算过）
//
// 为什么 total 必须金额加权：它要与 Deducted 同量纲，上层 ratio=Leftover/total
// 才是「未覆盖金额占比」。用 token 个数当 total 会让最贵的输出按最便宜的
// 权重切钱，实测少收 97.9%（推导见 store_consume_parts.go 文件头）。
//
// hit/miss/out 记的是「want 里已经扣掉多少」，用于判断三项是否都扣完；
// 它不能反推 deducted —— 历史包按比例换算后，两者不再是同一个数。
type partAccum struct {
	hit, miss, out int64 // want 里已扣掉的分项量
	deducted       int64 // 已扣的 total 量纲量
	total          int64 // EquivalentTokens(want)，金额加权
	singleNeed     int64 // 旧口径计费 token 数
	// singleConsumed 历史包累计扣掉的旧口径量
	//
	// 独立字段而不是复用 deducted：deducted 是换算后的 total 量纲，
	// 反推回 singleNeed 会引入二次取整误差。
	singleConsumed int64
}

// done 三项是否都已扣完
//
// 三项全扣完才算这一轮结束：某批次可能只吃掉了命中分项，
// 未命中与输出还得继续往后找批次。
func (a *partAccum) done(want PartUsage) bool {
	return a.hit >= want.Hit && a.miss >= want.Miss && a.out >= want.Out
}

// takeParts 从一份**分项包**里按三项各自的上限扣
//
// 每项独立计算「还能吃多少」：某批次输出额度只剩 10 而本轮要扣 500，
// 就只扣 10，剩余 490 继续找后面的批次 —— 绝不因为一项不足就整批跳过，
// 那会让「三项各自独立扣」退化成「最紧的那项决定整批能否使用」。
func (a *partAccum) takeParts(tx *mydb.Tx, g *Grant, want PartUsage) error {
	rem := g.PartRemain()
	tHit := minInt64(want.Hit-a.hit, rem.Hit)
	tMiss := minInt64(want.Miss-a.miss, rem.Miss)
	tOut := minInt64(want.Out-a.out, rem.Out)
	if tHit <= 0 && tMiss <= 0 && tOut <= 0 {
		return nil
	}
	// 上限条件写进 WHERE：行锁之外的第二道闸。三项各自一条，
	// 任一项越界即整条语句影响 0 行 → 本批跳过，绝不部分记账
	// （部分记账会让三项之间失去同一次调用的关联，对账时看不出缺口）。
	affected, _, err := tx.Exec(
		`UPDATE user_extra_grant_batches
		 SET token_used_hit = token_used_hit + ?, token_used_miss = token_used_miss + ?,
		     token_used_out = token_used_out + ?,
		     token_used = token_used + ?
		 WHERE id = ?
		   AND token_used_hit  + ? <= token_limit_hit
		   AND token_used_miss + ? <= token_limit_miss
		   AND token_used_out  + ? <= token_limit_out`,
		tHit, tMiss, tOut, tHit+tMiss+tOut, g.ID,
		tHit, tMiss, tOut)
	if err != nil {
		return err
	}
	if affected == 0 {
		// 行锁期间被别的事务改过（理论上不会发生）：跳过这批，
		// 剩余量留给后面的批次，绝不在这里重复记同一份量。
		return nil
	}
	a.hit += tHit
	a.miss += tMiss
	a.out += tOut
	// 金额加权累加：必须与 total = EquivalentTokens(want) 同口径。
	// 若这里按 token 个数累加，ratio 就变成「个数比金额」，实测少收 97.9%。
	a.deducted += EquivalentTokens(PartUsage{Hit: tHit, Miss: tMiss, Out: tOut})
	return nil
}

// takeSingle 从一份**历史包**（三项全 0）里按旧口径扣
//
// ## 为什么扣的是 singleNeed 而不是等价总量（2026-12-06 修）
//
// 历史包的 token_limit 是按旧口径（未命中 + 输出 + 缓存/10）标定的。
// 用等价总量去扣会让消耗速度快 3.37 倍（真实画像下），
// 用户看到「额度数字没变但掉得快了 3 倍多」——见 store_consume_parts.go
// 文件头的两套量纲推导。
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
func (a *partAccum) takeSingle(tx *mydb.Tx, g *Grant, want PartUsage) error {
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


