// 按分项扣减额度（2026-12-06）。
//
// ## 与 store_consume.go 的分工
//
// store_consume.go 的 ConsumeTier 是**旧单列口径**的扣减，行为一字不改
// （store_consume_test.go 盯着它）。本文件是新增能力：三项分项各自扣，
// 历史包回落单列口径。两者必须共存一段时间——存量包走旧口径、
// 新卖的包走分项，硬切会让所有历史订单的扣减速度突变。
//
// ## 并发与一致性完全照抄 ConsumeTier 的做法（理由见那个函数的注释）
//
//	① 事务内 SELECT ... FOR UPDATE 锁住该用户全部批次行
//	② 用**锁住的行**重新做档位过滤与 FIFO 分配（不信缓存）
//	③ 写入带分项上限条件并检查影响行数，作为行锁之外的第二道闸
//
// 唯一新增的判断是「这批走分项还是走单列」，而且必须在**同一个事务里、
// 用锁住的行数据**判断（g.HasParts()）。用缓存判断会出现：管理员刚把
// 一份历史包改成三类额度，而缓存里还是旧值 → 这轮按单列扣、下轮按分项扣，
// 同一份包的记账口径在中途切换，对账时无从解释。
package usergrant

import (
	"math"

	"aiapigo/internal/mydb"
)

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

// ConsumeParts 按分项扣减并返回扣减结果（并发安全）
//
// 参数：
//
//	u          折算前的实际分项量（调用方不要预先乘倍率）
//	mult       三项倍率（锚模型传 {1,1,1}；零值会被 Normalize 兜成 1）
//	singleNeed **旧口径**下本次调用的计费 token 数，即 app.TokenPlanTokens(原始用量)
//	           （未命中 + 输出 + 缓存/10）。只用于历史包，见下方量纲说明。
//	tier       本次调用落在哪个档位（<0 = 不限档位，仅供人工校正）
//
// ## 为什么 singleNeed 必须由调用方传入
//
// 本包不能 import app（循环依赖），而旧口径的公式属于 app 层
// （billingchannel.go 的 TokenPlanTokens）。在本包内重写一遍是重复实现，
// 两处迟早漂移 —— 一旦漂移，历史包的扣减速度就会在无人察觉的情况下变掉。
//
// 所以本包只回答「这个数怎么分配到历史包」，不回答「这个数怎么算出来」。
//
// ## 两种量纲：为什么必须分开（我最初写错过一次，留档警示）
//
// 分项口径与旧口径**不是同一个量纲**，只有命中率恰好 90%、输出恰好 1.5%
// 时才重合。按项目实测画像（命中 96.4% / 未命中 3.5% / 输出 0.5%）
// 消耗 1 亿原始 token：
//
//	旧口径  TokenPlanTokens = 350万 + 50万 + 9640万/10 = 13,640,000
//	等价总量 EquivalentTokens = (9640万*0.05+350万*2.60+50万*8.80)/0.398
//	                        = 46,030,151
//
// 比值 3.37 倍。若历史包按等价总量扣，用户原本能跑 1 亿原始 token 的包
// 会只够跑约 2967 万 —— 「额度数字没变但掉得快了 3 倍多」，运营无法解释。
//
// 因此：**历史包扣 singleNeed，分项包扣分项量**，两套量纲各自保持原样。
//
// ## 返回值量纲：等价总量（金额加权），不是 token 个数
//
//	total    = EquivalentTokens(want)，want = u.Scaled(mult)
//	Deducted = Σ EquivalentTokens(各批次实际扣掉的分项量)
//	         + 历史包部分：round(total × oldTake / singleNeed)
//	Leftover = total - Deducted（clamp >= 0）
//
// ## 为什么必须是金额加权而不是 token 个数（这一条是资损级的）
//
// 上层用法是 ratio = Leftover / total，然后 part = charged × ratio，
// 把未覆盖部分按比例转成余额。charged 是**金额**，所以 ratio 必须是
// 「未覆盖部分占总**金额**的比例」。
//
// 若 total 用 token 个数和（want.Sum()），而 Deducted 用金额加权，
// 两个量纲相除，比例完全失真。真实画像下（只有输出 50 万未覆盖）：
//
//	按 token 个数：50万 / 1亿            = 0.50%
//	按金额加权：  4.40 元 / 18.32 元      = 24.02%
//
// 差 48 倍 —— 用 token 个数切金额，等于把最贵的用量按最便宜的权重收费，
// 平台少收 97.9% 的应收款，而且不会报任何错。
//
// 所以 total 与 Deducted **两边都必须金额加权**（都是 EquivalentTokens 口径）。
//
// 自证两端：
//
//	全部被分项包覆盖 → Deducted = EquivalentTokens(want) = total → Leftover = 0
//	全部被历史包覆盖 → oldTake = singleNeed            → Deducted = total → Leftover = 0
func (s *Store) ConsumeParts(userID int, u PartUsage, mult PartMultiplier,
	singleNeed int64, tier int) (ConsumeResult, error) {
	res := ConsumeResult{}
	if s.DB == nil || userID <= 0 {
		return res, nil
	}
	want := u.Scaled(mult)
	total := EquivalentTokens(want)
	if total <= 0 && singleNeed <= 0 {
		return res, nil
	}
	now := s.now()
	err := s.DB.Tx(func(tx *mydb.Tx) error {
		rows, err := tx.Query(
			`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark,
			        token_limit_hit, token_limit_miss, token_limit_out,
			        token_used_hit, token_used_miss, token_used_out
			 FROM user_extra_grant_batches WHERE user_id = ? ORDER BY id ASC FOR UPDATE`, userID)
		if err != nil {
			return err
		}
		list := make([]*Grant, 0, len(rows))
		for _, row := range rows {
			list = append(list, grantFromRow(row))
		}
		// 用刚锁住的行过滤：缓存里的 Active 可能已经过期
		// （别的请求刚把某批扣满），以库为准才不会扣到已用尽的批次上。
		act := grantFilterByTier(NewGrantSet(list).Active(now), tier)
		if len(act) == 0 {
			// 没有批次覆盖本次档位：全部用量都是未覆盖量。
			// 必须显式赋值，零值会被调用方读成「全部被包买单」。
			res.Leftover = total
			return nil
		}
		res.Matched = true
		acc := &partAccum{total: total, singleNeed: singleNeed}
		for _, g := range partOrder(act) {
			if acc.done(want) {
				break
			}
			if g.HasParts() {
				if err := acc.takeParts(tx, g, want); err != nil {
					return err
				}
				acc.observe(g)
				continue
			}
			if err := acc.takeSingle(tx, g, want); err != nil {
				return err
			}
		}
		res.PolicyDivergence = acc.diverge
		res.Deducted = acc.deducted
		res.Leftover = total - res.Deducted
		if res.Leftover < 0 {
			res.Leftover = 0
		}
		return nil
	})
	if err != nil {
		// 写失败必须让调用方知道：静默吞掉等于「包没扣但请求成功」。
		return res, err
	}
	s.Invalidate(userID)
	return res, nil
}
