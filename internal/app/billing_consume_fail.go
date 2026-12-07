// 额度扣减失败的重试与补偿记录（2026-12-07，审查 #3）。
//
// ## 这个文件解决什么
//
// 额度池扣减（ConsumeTier / ConsumeParts）在事务失败时返回 (零值, err)，
// 而 Leftover 是零值 0 —— 调用方看到的是「全部被包买单了」。于是
// `if consume.Leftover > 0 { settleUncoveredTokens(...) }` 恒不成立：
// 既不扣包、也不转余额，只有一行 log.Printf。一次 DB 抖动 = 免单一次，
// 而攻击者只要制造锁竞争（同用户多密钥并发打满）就能把「偶发」变成
// 「稳定免费」。
//
// 两步补救：
//
//	① consumeWithRetry  有限重试 + 递增退避。失败几乎都是可重试的锁竞争
//	   （该事务对用户**全部**批次行 SELECT … FOR UPDATE，批次多 + 并发高
//	   时死锁/锁等待超时是常态），重试一次就能救回大半。
//	② recordConsumeFail     仍失败则写一条 billing_fail_records 补偿记录，
//	   并把该笔用量**整份**推给余额通道（宁可多收一笔可退，不可静默免单）。
//
// 两件事都必须做：只有重试没有记录，重试次数用尽后依然静默；只有记录没有
// 重试，则把可自愈的抖动也变成了人工工单。
package app

import (
	"log"
	"strings"
	"time"

	"aiapigo/internal/app/usergrant"
)

// consumeRetryTries 额度扣减的总尝试次数（含首次）
//
// 3 次是权衡：热路径上每次重试都挡在用户响应前面，而退避 20ms/40ms 已经
// 足够让一次死锁的另一方先提交。再多就是拿响应时间换边际收益。
const consumeRetryTries = 3

// consumeRetryBackoff 第 n 次重试前的等待（线性递增，单位毫秒）
//
// 用线性而不是指数：总等待上限只有 60ms，指数退避在这个量级上没有意义，
// 反而让代码看不出「最多等多久」。
const consumeRetryBackoff = 20 * time.Millisecond

// consumeWithRetry 有限重试额度扣减，返回结果、实际尝试次数、最后一次错误
//
// attempt 必须是「重新发起一次完整扣减事务」，不是「重发某条 SQL」。
func consumeWithRetry(attempt func() (usergrant.ConsumeResult, error)) (usergrant.ConsumeResult, int, error) {
	var res usergrant.ConsumeResult
	var lastErr error
	for i := 0; i < consumeRetryTries; i++ {
		res, lastErr = attempt()
		if lastErr == nil {
			return res, i + 1, nil
		}
		if i+1 >= consumeRetryTries || !consumeRetryable(lastErr) {
			return res, i + 1, lastErr
		}
		time.Sleep(consumeRetryBackoff * time.Duration(i+1))
	}
	return res, consumeRetryTries, lastErr
}

// consumeRetryable 该错误是否值得重试
//
// 只重试**可判定为「上一次一定没有生效」**的失败：
//
//	· 1213 死锁 / 1205 锁等待超时：MySQL 已经回滚该事务，重试不会二次扣减
//	· 连接类错误（EOF / i-o timeout / broken pipe / 2013 lost connection）：
//	  事务随连接一起消失，服务端同样已回滚
//
// 其余（唯一键冲突、列不存在、SQL 语法错）重试只会重复失败，白等两轮。
//
// ## 已知风险（写在这里，不藏着）
//
// 若 COMMIT 已经发出、服务端已提交，而客户端因网络超时没拿到响应，此时
// 错误文本与普通连接错误无法区分，重试会**再扣一次**。取这个方向的理由：
// 锁等待超时在「同用户多密钥并发」下是常态，而 COMMIT 后丢响应是低频事件；
// 一旦发生属于「多扣」，可由管理员按 billing_fail_records 与流水退还，
// 而「不重试」属于「少收」，且可被稳定复现成免费调用。
func consumeRetryable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{
		"error 1213", "deadlock",
		"error 1205", "lock wait timeout",
		"error 2006", "error 2013", "lost connection",
		"broken pipe", "connection reset", "i/o timeout", "unexpected eof",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// consumeFailRecord 一条待写入的扣减失败补偿记录
type consumeFailRecord struct {
	UserID       int
	KeyID        int
	SourceID     int
	RequestLogID int64
	Model        string
	Path         string // single=合计池（单列）、parts=分项
	Tier         int
	Attempts     int     // 已尝试次数（含首次）
	NeedTokens   int64   // 应扣的额度量（量纲随 Path 不同，写在 remark 里说明）
	ChargeYuan   float64 // 这次调用对应的应收金额
	Fallback     string  // balance=已回落余额通道、none=用完即停/无通道可用
	Reason       string
}

// recordConsumeFail 写一条扣减失败补偿记录（billing_fail_records）
//
// 写失败只打日志：这里已经是错误路径，补偿记录写不进去也不该让整次请求
// 再炸一次；但必须保证**调用方仍会收到扣减失败的 error**（见各调用点）。
//
// state 固定 0（待重放）：本版本只落记录不做自动重放，运营可按
// (state=0, created_at) 捞出全部漏扣的用量，用 request_log_id 回查原始请求。
func (a *App) recordConsumeFail(rec consumeFailRecord) {
	if a == nil || a.DB == nil || rec.UserID <= 0 {
		return
	}
	var logID any
	if rec.RequestLogID > 0 {
		logID = rec.RequestLogID
	}
	if _, _, err := a.DB.Exec(
		"INSERT INTO billing_fail_records "+
			"(user_id, client_key_id, source_id, request_log_id, model, path, tier, attempts, "+
			" need_tokens, charge_yuan, fallback, state, reason) "+
			"VALUES (?,?,?,?,?,?,?,?,?,?,?,0,?)",
		rec.UserID, maxInt(0, rec.KeyID), maxInt(0, rec.SourceID), logID,
		truncateUTF8(rec.Model, 100), truncateUTF8(rec.Path, 16), rec.Tier,
		maxInt(0, rec.Attempts), rec.NeedTokens, roundTo(rec.ChargeYuan, 6),
		truncateUTF8(rec.Fallback, 16), truncateUTF8(rec.Reason, 255)); err != nil {
		log.Printf("[billing] 写补偿记录失败 user=%d model=%s 应扣=%d 金额=%.6f: %v",
			rec.UserID, rec.Model, rec.NeedTokens, rec.ChargeYuan, err)
	}
}

// noteConsumeFail 扣包失败的统一善后：告警日志 + 补偿记录
//
// 两条扣减路径（单列 / 分项）都走这里，保证「失败的痕迹」只有一种形状：
// 同一组字段、同一条日志前缀，运营按 fallback 就能区分「有没有兜到钱」。
//
// fallback 的口径与 settleUncoveredTokens 完全一致（c == nil 或
// GrantExhaustStop 即「用完即停」，不扣余额）。两处必须同源，否则记录里写着
// 「已回落余额」而实际一分没扣，比不记更误导。
func (a *App) noteConsumeFail(c *Client, userID, tier int, need int64, charged float64,
	model string, sourceID int, requestLogID int64, path string, attempts int, cause error) {
	fallback := "none"
	if c != nil && !c.GrantExhaustStop {
		fallback = "balance"
	}
	log.Printf("[billing] 额度扣减失败（%s）user=%d key=%d model=%s tier=%d 应扣=%d 金额≈%.6f "+
		"尝试=%d 回落=%s: %v",
		path, userID, keyIDOf(c), model, tier, need, charged, attempts, fallback, cause)
	a.recordConsumeFail(consumeFailRecord{
		UserID:       userID,
		KeyID:        keyIDOf(c),
		SourceID:     sourceID,
		RequestLogID: requestLogID,
		Model:        model,
		Path:         path,
		Tier:         tier,
		Attempts:     attempts,
		NeedTokens:   need,
		ChargeYuan:   charged,
		Fallback:     fallback,
		Reason:       cause.Error(),
	})
}
