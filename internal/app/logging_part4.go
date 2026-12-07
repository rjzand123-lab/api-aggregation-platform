// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**余额变动内核**（billingApply）——入账与扣减的唯一入口。
// 与余额变动无关的通用小工具（minFloat / truncateUTF8 / dbTimeOrNil 等）
// 拆在 logging_util.go：加完「原子条件更新」的说明后本文件 242 行，
// 越过 240 死线，按职责拆而不是删注释。
package app

import (
	"errors"
	"log"
)

// errUserNotFound 余额内核找不到用户（入账失败的一种，需调用方感知）
var errUserNotFound = errors.New("用户不存在")

// billingApply 余额变动核心（入账与扣减同一入口）
//
// delta 正=入账、负=扣减；扣减按「先扣赠送、不足再扣充值」自动拆分。
//
// ## 2026-12-07 重写（审查 #2，资损级）
//
// 旧实现：SELECT 余额 → 在 Go 里减 → UPDATE ... SET balance = GREATEST(?, balance + ?)。
// 整段没有事务也没有行锁，余额门又只判 balance > 0，于是同一份余额可以被
// 十个并发请求各自「扣」一次，GREATEST 再把扣不到的差额静默免掉——平台
// 交付了十份上游成本，实收一份。现在：
//
//	入账 → creditBalance（只加；影响行数 0 说明用户不存在 → 报错）
//	扣减 → debitBalance（条件更新 + 影响行数判定；余额不足返回
//	                     insufficientBalanceError，带应收/实扣/差额）
//
// ## allowNegative（2026-12-03）只有**流式请求的消费扣费**传 true：
//
//	false → 余额下限 0（付不起就是付不起，不许透支）
//	true  → 余额下限 -MaxNegativeBalanceYuan（流中已吐出的内容必须能落地）
//
// 非流式请求的钱在响应回来时就结清了，扣成负数没有「已发出但还没计费的
// 内容」需要对冲，纯粹是开了后门。流式不同——流中余额可能被并发请求扣光。
//
// ## 赠送余额（granted_balance）永远钳 0，不跟着 allowNegative 放开：
// 赠送额度是平台白给的，透支它等于把赠品变成负债，账目上无法解释。
//
// ## 余额不足时会发生什么（重要）
//
// 请求已经成功返回，事后无法拒绝，所以钱还是要往回收：debitBalance 会把
// 余额收到下限为止（与旧行为一致），但差额不再静默——返回
// insufficientBalanceError，流水记**实扣**金额并在备注写清应收/实扣。
// 资金类调用方（支付到账）据此判定成败；扣费类调用方至少能在日志里看到
// 「没收全」，而不是以为一切正常。
//
// 返回 error（2026-12-06 起）：此前对 DB 失败全是静默 return / 忽略，于是
// 「支付回调入账」可以在余额一行都没写进去的情况下继续往下走，最终把订单
// 标成已发货——钱收了、余额没有，且没有任何日志。
func (a *App) billingApply(userID int, delta float64, typ, remark, operator string, meta billingMeta, allowNegative bool) error {
	if userID <= 0 || a.DB == nil {
		return errUserNotFound
	}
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

	// 赠送额度按批次结算过期（2026-11-23 / 2026-12-07）：
	// 先让到期批次清零，**并把未使用的赠送额从余额里扣掉**（见
	// grantbatch_part3.go），然后重读——否则「已过期但未结算」的金额会被
	// 当成可用赠送参与下面的扣费拆分，用户就白用了本该失效的额度；
	// 而且紧接着的余额更新按读到的余额算流水，读旧值会让 balance_after
	// 与实际库里差掉这笔到期扣减。
	if exp := a.expireGrantBatchesInto(userID); exp > 0 {
		if row2, err2 := a.DB.QueryRow(
			"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID); err2 == nil && row2 != nil {
			row = row2
		}
	}

	granted := floatOf(row, "granted_balance")
	if granted < 0 {
		// 脏数据钳 0：负数会让下面的 want 变成负值，进而把「扣赠送」翻成「加赠送」
		granted = 0
	}

	var grantDelta float64
	if delta < 0 {
		// 扣减：先扣赠送，扣的必须是**未过期**批次（FIFO：先到期的先扣）。
		//
		// 批次剩余之和可能小于 granted_balance（历史无批次入账的赠送），
		// 那部分无法定位到批次，只能按「无批次赠送」随总额一起扣掉——
		// 因此这里不比对 fromBatch 与 want 的差额，GrantBatchesConsume
		// 能扣多少扣多少，剩下的由下面的余额扣减从总额里扣。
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
	// 流水金额默认等于请求额；扣不足时改成实扣（见下面的 short 分支）
	amount := delta
	balanceAfter := roundTo(floatOf(row, "balance")+delta, 6)
	short := false
	switch {
	case delta < 0:
		res, derr := a.debitBalance(userID, -delta, balanceFloor, -grantDelta)
		if derr != nil {
			// 余额没写进去就必须让调用方知道：支付入账若在这里静默失败，
			// 订单会继续被标成「已发货」，而用户余额一分没加。
			log.Printf("billing: 扣减余额失败 user_id=%d delta=%v type=%s: %v", userID, delta, typ, derr)
			return derr
		}
		if !res.Full {
			short = true
			amount = -res.Taken
			balanceAfter = res.After
			// 赠送部分按实扣收敛，否则流水里的 grant_part 会大于实际扣掉的赠送
			grantDelta = -minFloat(-grantDelta, res.Taken)
		}
	case delta > 0:
		if cerr := a.creditBalance(userID, delta, grantDelta); cerr != nil {
			log.Printf("billing: 入账失败 user_id=%d delta=%v type=%s: %v", userID, delta, typ, cerr)
			return cerr
		}
	default:
		// delta == 0：管理员把余额改成了原值。不动库，但仍留一条流水
		// （与改造前一致：前端会看到「调整 0 元」这条记录）。
	}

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
	note := remark
	if short {
		note = remark + "（余额不足：应收 " + FmtMoney(-delta, 6) + " 元，实扣 " +
			FmtMoney(absFloat(amount), 6) + " 元）"
	}
	if _, _, err := a.DB.Exec(
		"INSERT INTO balance_logs "+
			"(user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id, "+
			" prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		userID, clientKeyID, typ, amount, balanceAfter, absFloat(grantDelta),
		truncateUTF8(meta.Model, 100), sourceID,
		maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
		logID, truncateUTF8(note, 200), truncateUTF8(operator, 50)); err != nil {
		// 余额已改而流水没写：账实不符，必须报错让调用方（资金入账）能
		// 感知到并留下痕迹。扣费路径忽略该错误不影响响应正确性。
		log.Printf("billing: 写余额流水失败 user_id=%d type=%s amount=%v: %v",
			userID, typ, amount, err)
		return err
	}
	if short {
		return &insufficientBalanceError{Want: -delta, Got: absFloat(amount), Floor: balanceFloor}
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
