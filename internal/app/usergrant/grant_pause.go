// 额度包的「异常输出」防护：可疑留证 + 自动暂停（2026-12-07）。
//
// ## 为什么需要这道闸（需求原话）
//
// 「缓存命中稍微降低一点，未命中依旧是那个比例，输出按 1% 计算……
//   如果买家的输出占比超过 0.6% 就开始记录详细请求并标记可疑；
//   输出 token 达到该包额度的 1% 就暂停这个包。」
//
// 原因是三档单价差 176 倍（命中 0.0256 / 未命中 1.28 / 输出 5.12 元每百万）。
// 包的额度是按「命中 92% / 未命中 7% / 输出 1%」这个成色标定的，
// 一旦某个用户的输出占比远超 1%（脚本刷长文、拿包当免费生成器），
// 同一份额度对应的上游成本会翻好几倍——包卖 10 元、成本几十元。
//
// ## 为什么判据是「输出占本份额度的比例」而不是「输出占本次调用的比例」
//
// 后者要靠滑动窗口统计，窗口参数（长度、样本下限）全是拍出来的，
// 而且同一个用户在不同窗口下结论会来回跳。前者只有一个分母——
// 这份包自己的额度——单调、可解释、可以当场复算给用户看：
//
//	已用输出 ÷ 本份额度 ≥ 0.6%  → 标记可疑（继续可用，但开始留证）
//	已用输出 ÷ 本份额度 ≥ 1%    → 暂停（不再参与扣减，余额与有效期保留）
//
// ## 暂停为什么不是「把额度清零」
//
// 暂停只改一个状态位：额度、已用量、到期时间全都不动。管理员核实是正常
// 使用（比如用户那几天恰好都在写长文）后一键恢复即可，不涉及任何补偿。
// 若直接扣额度，误判就要人工补发，那才是真正的资损与客诉来源。
//
// ## 恢复为什么要重置基线（PauseBaseOut）
//
// 恢复后若基线不动，用户下一次调用只加了几百个输出 token 就又越线，
// 表现为「点了恢复但一刷新又暂停了」。所以恢复时把基线抬到当前已用输出，
// 等于给一份新的 1% 预算——这是唯一能让人看懂的行为。
package usergrant

import (
	"time"

	"aiapigo/internal/mydb"
)

const (
	// SuspiciousOutPermille 可疑阈值（千分比）：输出达到本份额度的 0.7%
	//
	// 2026-12-08 由 6（0.6%）改为 7（0.7%）。需求方口径：「0.7% 开始可疑
	// 并且自动请求落盘，到了 1% 就暂停且说明可疑使用，等待查证」。
	//
	// 为什么可疑线要贴着暂停线（只差 0.3 个百分点）：可疑线的作用是
	// **提前拿到证据**，而不是提前警告。留太宽（0.6% vs 1%）会在真正越线
	// 前攒一堆用不上的样本；贴着线才能保证「暂停那一刻，前后几次调用的
	// 载荷都已在盘上」，管理员查证时不用等下一次复现。
	SuspiciousOutPermille = 7
	// PauseOutPermille 暂停阈值（千分比）：输出达到本份额度的 1%
	PauseOutPermille = 10

	// PauseReasonOutput 自动暂停的原因文案（后台直接展示，不翻译）
	//
	// 措辞是「疑似异常，待查证」而不是「违规」：暂停是**待核实**状态，
	// 管理员核实为正常使用后一键恢复即可（ResumeBatch），额度与有效期
	// 一分不动。写成「违规」会让客服话术变成「你被判定作弊了」。
	PauseReasonOutput = "疑似异常使用：输出占本份额度超过 1%，待管理员查证"
)

// pauseBase 输出占比的分母：本份额度（不限量包没有分母，返回 0）
//
// 用 token_limit 而不是另存一份「原始额度」：管理员把额度调高时，
// 分母跟着变大，暂停阈值自动变宽——这正是运营想要的语义
// （「给他加点额度就让他继续用」），不需要额外的解冻动作。
func (g *Grant) pauseBase() int64 {
	if g == nil || g.TokenLimit <= 0 {
		return 0
	}
	return g.TokenLimit
}

// OutputGuard 本份额度当前的输出防护状态（纯计算，不查库、不写库）
//
// 返回：
//
//	out        扣除基线后累计的输出 token（恢复过就只算恢复之后的）
//	suspicious 是否达到可疑阈值
//	paused     是否应当暂停（已暂停 或 刚达到暂停阈值）
func (g *Grant) OutputGuard() (out int64, suspicious, paused bool) {
	base := g.pauseBase()
	if base <= 0 {
		return 0, false, false
	}
	out = g.TokenUsedOut - g.PauseBaseOut
	if out < 0 {
		out = 0
	}
	// 整数比较而不是浮点：两者都是百万级以上的整数，乘 1000 不会溢出
	// （1e10 × 1000 = 1e13，远小于 int64 上限），但浮点相除会引入
	// 「刚好 1% 却判成 0.9999%」这种边界抖动。
	return out,
		out*1000 >= base*SuspiciousOutPermille,
		g.Paused || out*1000 >= base*PauseOutPermille
}

// guardPause 一次扣减之后检查该批次是否越线，越线则落库（事务内调用）
//
// ## 为什么必须在扣减的同一个事务里
//
// 暂停是「扣减的后果」，不是另一件独立的事。放到事务外，进程在
// 「扣减已提交、暂停还没写」之间崩溃，这份包会一直按正常额度继续被吃，
// 而它已经越线很久了——这类缺口没有任何日志能暴露。
//
// 参数 g 是**刚被更新过**的批次快照（调用方已把本次用量累加进
// TokenUsedOut），本函数不再自己加一次。
// 返回 (本次是否刚暂停, 本次是否刚标可疑)，供调用方把「这次调用造成了什么」
// 带回给上层写日志——只回一个 error 的话，上层只能事后查库，
// 而事后查库看到的是「当前状态」，无法区分「本次造成」与「之前就有」。
func (s *Store) guardPause(tx *mydb.Tx, g *Grant, now time.Time) (justPaused, justSuspicious bool, err error) {
	if tx == nil || g == nil || g.Paused {
		return false, false, nil
	}
	out, suspicious, paused := g.OutputGuard()
	if out <= 0 {
		return false, false, nil
	}
	ts := now.Format("2006-01-02 15:04:05")
	if paused {
		// 带 pause_state = 0 条件：并发下两个事务同时越线时只有一条写入，
		// 不会把 pause_at 反复刷新成更晚的时间（排查时那是错误证据）。
		affected, _, err := tx.Exec(
			`UPDATE user_extra_grant_batches
			 SET pause_state = 1, pause_at = ?, pause_reason = ?,
			     suspicious = 1, suspicious_at = COALESCE(suspicious_at, ?)
			 WHERE id = ? AND pause_state = 0`,
			ts, PauseReasonOutput, ts, g.ID)
		if err != nil {
			return false, false, err
		}
		if affected > 0 {
			g.Paused = true
			g.PauseAt = ts
			g.PauseReason = PauseReasonOutput
			g.Suspicious = true
			return true, true, nil
		}
		return false, false, nil
	}
	if suspicious && !g.Suspicious {
		// 可疑只标一次：这一位是「他曾经越线」的永久证据，
		// 不该因为后续恢复正常而被抹掉（恢复动作才清）。
		affected, _, err := tx.Exec(
			`UPDATE user_extra_grant_batches
			 SET suspicious = 1, suspicious_at = ?
			 WHERE id = ? AND suspicious = 0`, ts, g.ID)
		if err != nil {
			return false, false, err
		}
		if affected > 0 {
			g.Suspicious = true
			g.SuspiciousAt = ts
			return false, true, nil
		}
	}
	return false, false, nil
}

// ResumeBatch 管理员核实后恢复一份被自动暂停的额度
//
// 清三样东西：暂停状态、可疑标记、输出基线（抬到当前已用输出）。
// 额度与已用量一分不动——暂停从不清零，恢复也不补偿。
func (s *Store) ResumeBatch(userID, batchID int) error {
	if s.DB == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		`UPDATE user_extra_grant_batches
		 SET pause_state = 0, pause_at = NULL, pause_reason = '',
		     suspicious = 0, suspicious_at = NULL,
		     pause_base_out = token_used_out
		 WHERE id = ? AND user_id = ?`, batchID, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}
