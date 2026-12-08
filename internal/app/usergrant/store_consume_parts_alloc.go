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

import "aiapigo/internal/mydb"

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
	// diverge 本次调用是否产生「口径分歧」（AnyPart 下已用尽、Total 下还能用）
	//
	// 只做一次布尔累计而不是计数：一次调用里可能有多份包同时跨过分歧点，
	// 但需求方要的是「多少次调用会受影响」，按调用计一次才可加。
	diverge bool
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
func (a *partAccum) takeParts(tx *mydb.Tx, g *Grant, want PartUsage, peak bool) error {
	rem := g.PartRemain()
	tHit := minInt64(want.Hit-a.hit, rem.Hit)
	tMiss := minInt64(want.Miss-a.miss, rem.Miss)
	tOut := minInt64(want.Out-a.out, rem.Out)
	if tHit <= 0 && tMiss <= 0 && tOut <= 0 {
		return nil
	}
	// 峰时上限（2026-12-08）：均衡版包在峰时最多贡献一半额度。
	//
	// 分项包的「额度」是三项之和（mirrorLimit 的镜像），所以这里夹的是
	// 三项总量，再按比例摊回各项——不能只夹其中一项，那会让三项各自
	// 的上限失去意义（输出项被夹死、输入项照扣，总量仍然超）。
	tHit, tMiss, tOut = clampPartsPeak(g, tHit, tMiss, tOut, peak)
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
	// 同步批次的「已用」快照：本函数开头用的 rem := g.PartRemain() 是
	// **本次调用前**的剩余量，若不回写，循环结束后的口径分歧判定
	// （observe）看到的还是扣减前的状态 —— 那正是上一次调用的结论，
	// 会把同一次分歧重复记进相邻两次请求。回写后 g 与库里的行一致，
	// 判定不需要再查一次库。
	g.TokenUsedHit += tHit
	g.TokenUsedMiss += tMiss
	g.TokenUsedOut += tOut
	// 峰时用量与额度同事务记账（理由见 store_consume_out.go 同一处注释）
	if peak {
		addPeakUsed(tx, g, tHit+tMiss+tOut)
	}
	return nil
}

// observe 记录本次扣减是否产生「口径分歧」（供「切换能多放行多少」统计）
//
// 只在**扣减之后**调（takeParts 已把结果回写到 g），拿到的才是本次
// 调用的真实落点。判据见 grant_exhaust_count.go。
//
// 一个批次一次调用最多记一次：同一份包被多轮请求反复扣到同一状态时，
// 每次调用都是独立的一次「本来会被停掉」的证据，所以按**调用**计数
// 而不是按批次去重。这也是需求方要的口径（「有多少调用受影响」）。
func (a *partAccum) observe(g *Grant) {
	if a.diverge || g == nil {
		return
	}
	if g.PartPolicyDivergence() {
		a.diverge = true
	}
}
