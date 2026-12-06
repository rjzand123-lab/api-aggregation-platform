// 额度扣减的并发安全实现（2026-12-06 从 store_usage.go 拆出）。
//
// ## 为什么单独成文件
//
// 加上事务行锁与「按库最新值分配」后，store_usage.go 到了 245 行（超 240
// 死线）。拆分依据是职责：那边管**已用量的清零与人工校正**（Reset* /
// SetUsedBatch，都是管理员动作），本文件管**每次调用都要跑的扣减**。
//
// 两者失败面完全不同：前者是低频人工操作，错了能重来；后者在热路径上，
// 错了就是资损（并发扣穿）或白送（扣不上但请求成功）。
package usergrant

import (
	"aiapigo/internal/mydb"
)

// AddUsedTier 按档位匹配 + FIFO 扣减（tier<0 表示不限档位）
//
// 与 AddUsed 的关系：AddUsed 是它的「不限档位」快捷方式，保留原签名
// 以免动到 20+ 处既有调用点；计费链路走本函数。
func (s *Store) AddUsedTier(userID int, tokens int64, tier int) error {
	_, err := s.ConsumeTier(userID, tokens, tier)
	return err
}

// ConsumeResult 一次额度扣减的结果（供计费链路判断「有没有兜住」）
//
// ## 为什么要把结果交回去（2026-12-06）
//
// 旧实现扣完就结束，调用方无法区分三种完全不同的情况：
//
//	扣满了        —— 正常，走 Token Plan 通道
//	一份都没匹配上 —— 本次档位没有任何包覆盖，**一分钱都没收到**
//	只扣了一部分   —— 包在半路用尽，剩下的量没有归属，同样没收钱
//
// 三者混在一起时，后两种就是「请求成功、包没扣、余额也没扣」的白送路径。
// 计费链路必须看到 Deducted 与 Leftover 才能决定「剩余部分是否转余额」。
type ConsumeResult struct {
	// Matched 是否有批次被本次档位匹配上（false = 没有包为这次调用买单）
	Matched bool
	// Deducted 实际记入各批次 token_used 的总量
	Deducted int64
	// Leftover 没有归属的剩余量（= tokens - Deducted，脏数据下不会为负）
	Leftover int64
	// PolicyDivergence 本次扣减是否产生了「口径分歧」（2026-12-06）
	//
	// 语义：这次扣减之后，**在 PolicyAnyPart 口径下该包已算用尽，
	// 而在 PolicyTotal 口径下还算可用**。它是「切到总量口径能多放行
	// 多少次调用」的直接证据，计数与落库由 app 层负责。
	//
	// 为什么放在结果结构里而不是让调用方自己再判一次：
	// 判定需要「扣减后」的批次状态，而扣减后的事务已经提交、行锁已释放，
	// 调用方再查一次拿到的是**并发之后**的值，统计会漂。这里返回的是
	// 事务内那一瞬间的结论，才与「这次调用是否真被停掉」严格对应。
	PolicyDivergence bool
}

// ConsumeTier 按档位 FIFO 扣减并返回扣减结果（并发安全）
//
// ## 为什么必须在事务里加行锁（2026-12-06 修）
//
// 旧实现先从**缓存**读出各批 token_used，算好每批该扣多少，再逐条
// UPDATE ... SET token_used = token_used + ?（没有上限条件、没有行锁）。
// 两个并发请求同时读到「还剩 1000」，就都会各扣 1000 —— 包被扣穿，
// 而额度上限形同虚设。
//
// 现在的做法：
//
//	① 事务内 SELECT ... FOR UPDATE 锁住该用户全部批次行，读到的是**库里的
//	   最新值**而不是缓存值；缓存只用于展示与预检，不再决定实际可扣量。
//	② 用读到的值重新做一次「档位过滤 + FIFO 分配」。
//	③ 写入仍带 `AND token_used + ? <= token_limit` 上限条件并检查影响行数，
//	   作为第二道闸：即使锁语义在某些引擎/隔离级别下退化，也不会扣穿。
//
// 为什么不用「先 UPDATE 再看 RowsAffected 重试」的乐观方案：重试要重算
// 剩余量，而剩余量依赖本轮已扣的结果，循环里容易把同一份量记两次。
// 行锁让「读—算—写」变成一个整体，逻辑只有一份。
func (s *Store) ConsumeTier(userID int, tokens int64, tier int) (ConsumeResult, error) {
	res := ConsumeResult{}
	if s.DB == nil || userID <= 0 || tokens <= 0 {
		return res, nil
	}
	now := s.now()
	err := s.DB.Tx(func(tx *mydb.Tx) error {
		rows, err := tx.Query(
			`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark
			 FROM user_extra_grant_batches WHERE user_id = ? ORDER BY id ASC FOR UPDATE`, userID)
		if err != nil {
			return err
		}
		list := make([]*Grant, 0, len(rows))
		for _, row := range rows {
			list = append(list, grantFromRow(row))
		}
		// 用**刚锁住的行**重新过滤：缓存里的 Active 可能已经过期
		// （别的请求刚把某批扣满），以库为准才不会扣到已用尽的批次上。
		act := grantFilterByTier(NewGrantSet(list).Active(now), tier)
		if len(act) == 0 {
			// 没有批次覆盖本次档位：**全部用量都是未覆盖量**。
			//
			// 这里必须显式赋值，不能靠 res 的零值：零值 Leftover=0 会被
			// 调用方读成「全部都被包买单了」，而事实恰恰相反——一分钱
			// 都没收到。这正是「请求成功、包没扣、余额也没扣」那条白送
			// 路径在结果层的表现形式。
			res.Leftover = tokens
			return nil
		}
		res.Matched = true

		left := tokens
		for _, g := range act {
			if left <= 0 {
				break
			}
			take := left
			if g.TokenLimit > 0 {
				rem := g.TokenLimit - g.TokenUsed
				if rem <= 0 {
					continue
				}
				if take > rem {
					take = rem
				}
			}
			// 上限条件写进 WHERE：作为行锁之外的第二道闸。
			// 不限量批次（token_limit<=0）没有上限，只能按 id 更新。
			var affected int64
			if g.TokenLimit > 0 {
				affected, _, err = tx.Exec(
					`UPDATE user_extra_grant_batches SET token_used = token_used + ?
					 WHERE id = ? AND token_used + ? <= token_limit`, take, g.ID, take)
			} else {
				affected, _, err = tx.Exec(
					`UPDATE user_extra_grant_batches SET token_used = token_used + ? WHERE id = ?`,
					take, g.ID)
			}
			if err != nil {
				return err
			}
			if affected == 0 {
				// 行锁期间被别的事务改过（理论上不会发生）：跳过这批，
				// 剩余量留给后面的批次，绝不在这里重复记同一份量。
				continue
			}
			res.Deducted += take
			left -= take
		}
		res.Leftover = tokens - res.Deducted
		return nil
	})
	if err != nil {
		// 写失败必须让调用方知道：静默吞掉等于「包没扣但请求成功」。
		return res, err
	}
	s.Invalidate(userID)
	return res, nil
}

// grantFilterByTier 过滤出「覆盖指定档位」的批次（tier<0 = 不过滤）
//
// 判据是 `TierMask & (1<<tier) != 0`：一份包声明自己开放哪些档位，
// 只有这次调用落在它开放的档位里，才该由它买单。
//
// ## 为什么不是「取最高档匹配」
//
// 有人会想「调高级就该扣开高级的那份包」，但一份包可能同时开
// bit0|bit1|bit2（历史数据与管理员手发都可能有）。按「包含该档」判定
// 天然支持这种多档包，且不需要额外定义「包的有效档位」。
//
// ## 为什么不过滤 kind（赠送 vs 付费）
//
// 赠送包与付费包在**计费上完全等价**（差别只在限速，见 grantset_tier.go）。
// 这里按档位匹配就够了；再加 kind 过滤会让「管理员发的赠送高级量包」
// 永远扣不到，等于白送。
func grantFilterByTier(list []*Grant, tier int) []*Grant {
	if tier < 0 {
		return list
	}
	bit := 1 << uint(tier)
	out := make([]*Grant, 0, len(list))
	for _, g := range list {
		if g != nil && g.TierMask&bit != 0 {
			out = append(out, g)
		}
	}
	return out
}

