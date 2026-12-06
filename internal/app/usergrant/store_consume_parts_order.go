// 分项扣减的分配顺序与整数工具（2026-12-06 从 store_consume_parts_alloc.go 拆出）。
//
// 单独成文件的原因：那边加完「金额加权量纲 + error 检查」后到 240 行附近，
// 再放顺序调整就会超死线。拆分依据是职责：那边管「这一批扣多少」，
// 本文件管「按什么顺序扣」与几个纯算术工具。
package usergrant


// splitByRatio 把 total 按 u 的三项占比摊开（余数给输出项）
//
// 余数给输出项是刻意的：输出是三项里单价最高、也最常先耗尽的一项，
// 让它在展示口径上多担一点，宁可显得紧也不显得宽松。
func splitByRatio(total int64, u PartUsage) (int64, int64, int64) {
	sum := u.Sum()
	if total <= 0 || sum <= 0 {
		return 0, 0, 0
	}
	hit := total * u.Hit / sum
	miss := total * u.Miss / sum
	out := total - hit - miss
	if out < 0 {
		out = 0
	}
	return hit, miss, out
}

// partOrder 分配顺序：有限包在前，不限量包殿后
//
// ## 为什么必须调整顺序（2026-12-06）
//
// 不限量历史包（token_limit<=0）的 Exhausted() 恒 false、Unlimited() 恒 true，
// 因此它会**永远**留在 Active() 里。若它排在前面，本次用量会被它整份吃掉，
// 后面的有限包永远扣不到 —— 等于「谁不限量谁就永远不被消耗」，
// 与 FIFO「先到期的先用完」正好相反，也让有限包的到期作废变成白送。
//
// 为什么不改 sortFIFO：那是 ConsumeTier 与 Active() 共用的排序，
// 改它会改变既有扣减行为（store_consume_test.go 盯着）。这里只在
// ConsumeParts 的分配循环内局部调整，不影响任何既有语义。
func partOrder(list []*Grant) []*Grant {
	out := make([]*Grant, 0, len(list))
	var unlimited []*Grant
	for _, g := range list {
		if g == nil {
			continue
		}
		if g.TokenLimit <= 0 && !g.HasParts() {
			unlimited = append(unlimited, g)
			continue
		}
		out = append(out, g)
	}
	return append(out, unlimited...)
}

// minInt64 取较小值（负数一律按 0：剩余量为负时不该「倒扣」）
func minInt64(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a < b {
		return a
	}
	return b
}
