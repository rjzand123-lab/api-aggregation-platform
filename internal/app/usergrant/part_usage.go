// 分项量的数据与算术：PartUsage / PartMultiplier 及其折算方法。
//
// ## 为什么与「怎么扣库」分开
//
// store_consume_parts.go 回答的是「这笔用量怎么落到具体批次上」（事务、行锁、
// FIFO、历史包回落），本文件回答的是「三项原始量怎么折算成应扣量」。
// 两者的改动理由完全不同：改倍率口径动这里，改并发与分配动那边。
//
// ## 折算为什么必须集中在这里
//
// 调用方只报**折算前**的原始量（hit=cached、miss=prompt-cached、out=completion），
// 倍率只在 Scaled 里乘一次。若让调用方各自先乘一遍，改倍率时必然漏改某处，
// 扣减量凭空差一个倍数——这类错误不报错，只让账对不上。
package usergrant

import "math"

// PartUsage 三项**折算前**的实际 token 量
//
// 「折算前」是这个类型唯一重要的事：倍率由 ConsumeParts 内部乘，
// 调用方只报原始量（hit = cached、miss = prompt-cached、out = completion）。
// 若调用方自己先乘一遍，改倍率时就会漏改一处，扣减量凭空差一个倍数。
type PartUsage struct {
	Hit  int64 // 缓存命中输入
	Miss int64 // 缓存未命中输入
	Out  int64 // 输出
}

// Sum 三项之和（仅用于日志与「是否全 0」判断，不要拿它做扣减）
func (u PartUsage) Sum() int64 { return u.Hit + u.Miss + u.Out }

// PartMultiplier 三项跨模型倍率（锚模型恒 1/1/1，见跨模型折算规则 1.1）
//
// 倍率可以小于 1（挂牌价低于 Plan 基准售价的模型），**不得钳到 >=1**：
// 钳制会让包内额度与售价脱钩，那是口径错误而不是保护。
type PartMultiplier struct {
	Hit  float64
	Miss float64
	Out  float64
}

// Normalize 缺省/异常倍率按 1 处理
//
// 0 与负数不是合法的倍率（0 会让扣减量恒为 0 = 白送，负数会倒赚额度）。
// 调用方漏填某分项时，按 1 处理是唯一不会放大资损的方向。
func (m PartMultiplier) Normalize() PartMultiplier {
	fix := func(v float64) float64 {
		if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return 1
		}
		return v
	}
	return PartMultiplier{Hit: fix(m.Hit), Miss: fix(m.Miss), Out: fix(m.Out)}
}

// Scaled 按倍率折算成**应扣的分项额度量**（四舍五入到整数 token）
//
// 取整放在这里而不是每次扣减里：同一份用量被拆到多个批次时，
// 各批次必须围绕同一个总量分配，逐批取整会在多批场景下累积误差
// （每批各丢不到 1 token，批次越多丢得越多）。
func (u PartUsage) Scaled(m PartMultiplier) PartUsage {
	m = m.Normalize()
	return PartUsage{
		Hit:  scalePart(u.Hit, m.Hit),
		Miss: scalePart(u.Miss, m.Miss),
		Out:  scalePart(u.Out, m.Out),
	}
}

// scalePart 单项折算（负量钳到 0：脏数据不得变成「倒赚额度」）
func scalePart(n int64, mult float64) int64 {
	if n <= 0 {
		return 0
	}
	v := int64(math.Round(float64(n) * mult))
	if v < 0 {
		return 0
	}
	return v
}
