// 单列（合计池）扣减的实现，带输出记账与暂停检查（2026-12-07）。
//
// ## 为什么从 store_consume.go 拆出
//
// 加入「输出单独记账 + 越线暂停」后那个文件到了 309 行（超 240 死线）。
// 拆分依据是职责：那边管**结果结构与档位过滤**（一次扣减的对外契约），
// 本文件管**一次扣减的事务本体**（锁行、FIFO 分配、写库、越线检查）。
//
// ## 为什么输出必须在这个事务里记
//
// 防护规则判的是「已用输出 ÷ 本份额度」。若输出与额度分两个事务写，
// 进程在两者之间崩溃就会出现「额度扣了、输出没记」——于是这个用户
// 永远越不了线，防护彻底失效，而且没有任何日志能暴露（两个事务各自
// 都成功了）。同一个事务保证「额度与输出要么一起前进，要么一起不动」。
package usergrant

import (
	"math"

	"aiapigo/internal/mydb"
)

// ConsumeTierOut 按档位 FIFO 扣减，同时记输出并检查越线（并发安全）
//
// ## 为什么输出要单独记（2026-12-07）
//
// 额度是合计池（token_used 一个数），但「输出占了多少」必须能查到：
// 输出单价是命中价的 200 倍，输出占比异常的用户会让同一份额度的上游成本
// 翻几倍。防护规则（见 grant_pause.go）判的就是「已用输出 ÷ 本份额度」。
//
// 旧实现只在分项路径写过 token_used_out，合计池路径这一列恒为 0 ——
// 于是「输出占比」这个指标在库里根本不存在，任何统计都无从做起。
//
// ## 参数 out 的量纲
//
// 与 tokens 同一口径（已乘跨模型倍率的额度 token），不是原始 completion。
// 这样「输出/额度」与「已用/额度」同源，两个比例可比。
// out<=0 时退化为「不记输出」，行为与旧实现完全一致。
//
// ## 并发与一致性完全照抄 ConsumeTier 的做法
//
//	① 事务内 SELECT ... FOR UPDATE 锁住该用户全部批次行
//	② 用**锁住的行**重新做档位过滤与 FIFO 分配（不信缓存）
//	③ 写入带上限条件并检查影响行数，作为行锁之外的第二道闸
// ## 两个入口（2026-12-08 加峰时后）
//
//	ConsumeTierOut     不区分峰谷（管理员手工校正、迁移脚本等）
//	ConsumeTierOutPeak 由计费链路调用，显式告知「此刻是否峰时」
//
// 保留无峰时入口而不是把 peak 塞进原签名：扣减有 20+ 处调用点与 20 个测试，
// 一次性改签名会把「不涉及峰时的调用」也拖进来，反而增加改错面。
func (s *Store) ConsumeTierOut(userID int, tokens int64, tier int, out int64) (ConsumeResult, error) {
	return s.ConsumeTierOutPeak(userID, tokens, tier, out, false)
}

// ConsumeTierOutPeak 同 ConsumeTierOut，但按 peak 执行均衡版的峰时上限
func (s *Store) ConsumeTierOutPeak(userID int, tokens int64, tier int, out int64, peak bool) (ConsumeResult, error) {
	res := ConsumeResult{}
	if s.DB == nil || userID <= 0 || tokens <= 0 {
		return res, nil
	}
	if out < 0 {
		out = 0
	}
	if out > tokens {
		// 输出不可能超过本次总量：脏数据（上游 usage 自相矛盾）时钳住，
		// 否则下一批会记出「输出比扣掉的量还多」，防护判据立刻失真。
		out = tokens
	}
	now := s.now()
	err := s.DB.Tx(func(tx *mydb.Tx) error {
		rows, err := tx.Query(
			`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark,
			        token_limit_hit, token_limit_miss, token_limit_out,
			        token_used_hit, token_used_miss, token_used_out,
			        pause_state, pause_at, pause_reason, pause_base_out, suspicious, suspicious_at
			 FROM user_extra_grant_batches WHERE user_id = ? ORDER BY id ASC FOR UPDATE`, userID)
		if err != nil {
			return err
		}
		list := make([]*Grant, 0, len(rows))
		for _, row := range rows {
			list = append(list, grantFromRow(row))
		}
		// 用**刚锁住的行**重新过滤：缓存里的 Active 可能已经过期
		// （别的请求刚把某批扣满或刚被暂停），以库为准才不会扣到
		// 已经不该用的批次上。
		act := grantFilterByTier(NewGrantSet(list).Active(now), tier)
		if len(act) == 0 {
			// 没有批次覆盖本次档位：**全部用量都是未覆盖量**。
			// 必须显式赋值，零值会被调用方读成「全部被包买单」。
			res.Leftover = tokens
			return nil
		}
		res.Matched = true

		left := tokens
		leftOut := out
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
			// 峰时上限（2026-12-08）：均衡版包在峰时最多贡献一半额度。
			// 夹到 0 时本批跳过，剩余量自然落到后面的批次（见 peak_cap.go）。
			take = peakClamp(g, take, peak)
			if take <= 0 {
				continue
			}
			// 输出按「本次调用里输出的占比」摊到这一批：同一份用量被拆到
			// 多个批次时各批必须围绕同一个总量分配，逐批各自全量记一次
			// 会让输出总量凭空翻几倍（防护判据随之虚高，正常用户被误停）。
			outTake := int64(0)
			if leftOut > 0 && left > 0 {
				outTake = int64(math.Round(float64(take) * float64(leftOut) / float64(left)))
				if outTake > leftOut {
					outTake = leftOut
				}
				if outTake > take {
					outTake = take
				}
			}
			// 上限条件写进 WHERE：作为行锁之外的第二道闸。
			// 不限量批次（token_limit<=0）没有上限，只能按 id 更新。
			var affected int64
			if g.TokenLimit > 0 {
				affected, _, err = tx.Exec(
					`UPDATE user_extra_grant_batches
					 SET token_used = token_used + ?, token_used_out = token_used_out + ?
					 WHERE id = ? AND token_used + ? <= token_limit`, take, outTake, g.ID, take)
			} else {
				affected, _, err = tx.Exec(
					`UPDATE user_extra_grant_batches
					 SET token_used = token_used + ?, token_used_out = token_used_out + ?
					 WHERE id = ?`, take, outTake, g.ID)
			}
			if err != nil {
				return err
			}
			if affected == 0 {
				// 行锁期间被别的事务改过（理论上不会发生）：跳过这批，
				// 剩余量留给后面的批次，绝不在这里重复记同一份量。
				continue
			}
			// 把本次扣减回写到内存快照：越线检查读的是「扣减后」的值，
			// 不回写就会一直拿扣减前的数判断，永远差一次调用才停。
			g.TokenUsed += take
			g.TokenUsedOut += outTake
			// 峰时用量必须与额度在同一个事务里记账：分成两个事务，
			// 崩溃在中间会出现「额度扣了、峰时没记」——于是这份包的峰时
			// 上限被无限次重置，约束彻底失效且无日志可查。
			if peak {
				addPeakUsed(tx, g, take)
			}
			jp, js, gerr := s.guardPause(tx, g, now)
			if gerr != nil {
				return gerr
			}
			if jp {
				res.PausedBatches = append(res.PausedBatches, g.ID)
			}
			if js {
				res.SuspiciousBatches = append(res.SuspiciousBatches, g.ID)
			}
			res.Deducted += take
			left -= take
			leftOut -= outTake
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
