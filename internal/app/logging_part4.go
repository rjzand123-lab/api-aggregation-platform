// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
	"time"
)

// billingApply 余额变动核心（入账与扣减同一入口）
//
// delta 正=入账、负=扣减；扣减按「先扣赠送、不足再扣充值」自动拆分。
// 余额/赠送均 clamp ≥0：防止「充值少量后发起超大请求」把余额扣成负数（透支白嫖）。
func (a *App) billingApply(userID int, delta float64, typ, remark, operator string, meta billingMeta) {
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		return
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

	// 余额与赠送均 clamp ≥0
	a.DB.Exec("UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = GREATEST(0, balance + ?) WHERE id = ?",
		grantDelta, delta, userID)

	// 流水：balance_after 与 UPDATE 的 clamp 保持一致
	balanceAfter := roundTo(maxFloat(0, floatOf(row, "balance")+delta), 6)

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
	a.DB.Exec(
		`INSERT INTO balance_logs
			(user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id,
			 prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		userID, clientKeyID, typ, delta, balanceAfter, absFloat(grantDelta),
		truncateUTF8(meta.Model, 100), sourceID,
		maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
		logID, truncateUTF8(remark, 200), truncateUTF8(operator, 50))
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
