// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"errors"
	"log"
	"strings"
	"time"
)

// errUserNotFound 余额内核找不到用户（入账失败的一种，需调用方感知）
var errUserNotFound = errors.New("用户不存在")

// billingApply 余额变动核心（入账与扣减同一入口）
//
// delta 正=入账、负=扣减；扣减按「先扣赠送、不足再扣充值」自动拆分。
// 余额/赠送默认 clamp ≥0：防止「充值少量后发起超大请求」把余额扣成负数（透支白嫖）。
//
// allowNegative（2026-12-03）只有**流式请求的消费扣费**传 true，其余全部 false：
//
//	false → GREATEST(0, balance + delta)
//	true  → GREATEST(-MaxNegativeBalanceYuan, balance + delta)
//
// 为什么非流式绝不能透支：非流式请求的钱在响应回来时就结清了，扣成负数
// 没有任何「已发出但还没计费的内容」需要对冲，纯粹是开了后门。
// 流式不同——流中余额可能被并发请求扣光，本次已经吐出去的内容必须能落地。
//
// 赠送余额（granted_balance）**永远**钳 0，不跟着 allowNegative 放开：
// 赠送额度是平台白给的，透支它等于把赠品变成负债，账目上无法解释。
//
// 返回 error（2026-12-06）：此前它对所有 DB 失败都是静默 return / 忽略，
// 于是「支付回调入账」这条路径可以在余额一行都没写进去的情况下继续往下走，
// 最终把订单标成已发货——钱收了、余额没有，且没有任何日志。资金类调用方
// 必须据此判定成败；扣费类调用方可以忽略（少扣一次不该阻断响应）。
func (a *App) billingApply(userID int, delta float64, typ, remark, operator string, meta billingMeta, allowNegative bool) error {
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		if err == nil {
			err = errUserNotFound
		}
		log.Printf("billing: 读用户余额失败 user_id=%d: %v", userID, err)
		return err
	}
	delta = roundTo(delta, 6)

	// 赠送额度按批次结算过期（2026-11-23）：
	// 先让已到期批次清零，再读 granted_balance —— 否则「已过期但未结算」的
	// 金额会被当成可用赠送参与扣费拆分，用户就白用了本该失效的额度。
	// 结算差额的最后一步（granted_balance 减到未过期之和）在下面统一做。
	a.expireGrantBatchesInto(userID)

	granted := floatOf(row, "granted_balance")

	var grantDelta float64
	if delta < 0 {
		// 扣减：先扣赠送，扣的必须是**未过期**批次（FIFO：先到期的先扣）。
		//
		// 批次剩余之和可能小于 granted_balance（历史无批次入账的赠送），
		// 那部分无法定位到批次，只能按「无批次赠送」随总额一起扣掉——
		// 因此这里不比对 fromBatch 与 want 的差额，GrantBatchesConsume
		// 能扣多少扣多少，剩下的由下面统一的 UPDATE 从总额里扣。
		want := minFloat(granted, -delta)
		a.GrantBatchesConsume(userID, want)
		grantDelta = -want
	} else {
		grantDelta = roundTo(minFloat(maxFloat(meta.GrantPart, 0), delta), 6)
		if grantDelta > 0 {
			// 每笔赠送入账都单独成批：这样不同有效期的赠送互不影响。
			// ExpireDays <= 0 表示永不过期（写成 NULL 的批次）。
			a.GrantBatchAdd(userID, grantDelta, grantBatchSourceOf(typ), remark, meta.ExpireDays)
		}
	}

	// 余额下限：默认 0，流式透支路径 -MaxNegativeBalanceYuan（见函数注释）
	balanceFloor := balanceFloorFor(allowNegative)
	if _, _, err := a.DB.Exec("UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = GREATEST(?, balance + ?) WHERE id = ?",
		grantDelta, balanceFloor, delta, userID); err != nil {
		// 余额没写进去就必须让调用方知道：支付入账若在这里静默失败，
		// 订单会继续被标成「已发货」，而用户余额一分没加。
		log.Printf("billing: 更新余额失败 user_id=%d delta=%v type=%s: %v",
			userID, delta, typ, err)
		return err
	}

	// 流水：balance_after 必须与 UPDATE 的 clamp 逐字一致
	//
	// 这里曾用 maxFloat(0, ...)，于是透支扣费在流水里记成 0、而库里是负数，
	// 对账时「用户余额」与「流水末笔」对不上，且差额随每笔透支累积。
	balanceAfter := roundTo(maxFloat(balanceFloor, floatOf(row, "balance")+delta), 6)

	var clientKeyID any
	if meta.KeyID > 0 {
		clientKeyID = meta.KeyID
	}
	var sourceID any
	if meta.SourceID > 0 {
		sourceID = meta.SourceID
	}
	var logID any
	if meta.RequestLogID > 0 {
		logID = meta.RequestLogID
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO balance_logs
			(user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id,
			 prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		userID, clientKeyID, typ, delta, balanceAfter, absFloat(grantDelta),
		truncateUTF8(meta.Model, 100), sourceID,
		maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
		logID, truncateUTF8(remark, 200), truncateUTF8(operator, 50)); err != nil {
		// 余额已改而流水没写：账实不符，必须报错让调用方（资金入账）能
		// 感知到并留下痕迹。扣费路径忽略该错误不影响响应正确性。
		log.Printf("billing: 写余额流水失败 user_id=%d type=%s amount=%v: %v",
			userID, typ, delta, err)
		return err
	}
	return nil
}

// balanceFloorFor 余额钳位下限：普通扣费钳 0，流式透支钳 -MaxNegativeBalanceYuan
//
// 单独提成函数是为了能被单测钉住：这条 SQL 的 clamp 一旦写错（比如把
// allowNegative 的反向传进 GREATEST），只会表现为「偶尔透支一点点」或
// 「用户余额变成负数但没人发现」，编译期与常规回归都看不出来。
func balanceFloorFor(allowNegative bool) float64 {
	if allowNegative {
		return -MaxNegativeBalanceYuan
	}
	return 0
}

// ---------------------------------------------------------------- 工具

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// truncateUTF8 按 UTF-8 边界截断（对应 PHP 的 mb_strcut）
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut-- // 退到多字节字符起点
	}
	return s[:cut]
}

var _ = strings.TrimSpace

// dbTimeOrNil 时间转 DB 值（零值写 NULL，避免 0000-00-00）
//
// recv_at / sent_at / resp_at 是毫秒级时间列，用于诊断「请求在哪一段耗时」。
// 早期这三个字段只在结构体里定义、从未写入，导致日志里全是 NULL，
// 出问题时无法区分是网络慢、上游慢还是我们自己处理慢。
func dbTimeOrNil(t time.Time, loc *time.Location) any {
	if t.IsZero() {
		return nil
	}
	return t.In(loc).Format("2006-01-02 15:04:05.000")
}
