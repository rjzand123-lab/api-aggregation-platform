// 余额变动的原子原语（2026-12-07）。
//
// ## 为什么单独成文件
//
// 旧实现在 billingApply 里「先 SELECT 出余额 → 在 Go 里减 → 再 UPDATE 写回」，
// 并用 GREATEST(0, …) 兜住负数。两个问题合起来就是资损（审查 2026-12-07 #2）：
//
//	① 读完到写回之间没有任何锁，同一份余额被并发请求各自「扣」一次，全部放行
//	② GREATEST 把「扣不到的钱」静默免掉，账面上看不出任何失败
//
// 现在把「钱到底有没有落到 users.balance 上」收敛成两个原语，判据只有一条：
// **影响行数**。上层（logging_part4.go 的 billingApply）只负责拆分
// 赠送/充值、写流水、把失败上抛。
//
// ## 为什么不用「事务 + SELECT … FOR UPDATE」
//
// billingApply 前后还要调批次结算（expireGrantBatchesInto 自己也开事务、
// 也写 users 行），在一个持锁事务里跨连接再开事务必然自锁。单语句条件更新
// 本身就是原子的：既满足「并发下必须真扣」，也不会把行锁持有时间拉长到
// 跨越多次往返。
//
// ## 三种原语的分工
//
//	creditBalance  入账（delta > 0）      —— 只加，无需条件
//	debitBalance   扣费（delta < 0）      —— 条件更新，不足时转 sweepBalance
//	sweepBalance   余额不足时的「补收」    —— CAS 重试，把能收的收干净
package app

import "errors"

// errBalanceBusy 余额 CAS 连续失败（并发抢占过于频繁，本次未能落账）
var errBalanceBusy = errors.New("余额正被并发修改，本次未能落账")

// balanceSweepTries 「余额不足」时补收剩余的 CAS 尝试次数
//
// 补收只在异常路径（余额付不起本次消费）才会走，正常扣费一次都不进。
// 次数故意小：它挡在用户响应前面，而补收的钱本来就注定收不全，
// 多试几次的边际收益远低于让请求多等三轮往返的代价。
const balanceSweepTries = 3

// insufficientBalanceError 余额不足：应收 > 实收
//
// 单独成类型而不是 errors.New 拼字符串：调用方要能按类型判定
// （例如结算路径要区分「一分没扣」与「扣了一部分」），
// 日志里也要能一眼看到差额，而不是只看到「扣成 0 了」。
type insufficientBalanceError struct {
	Want  float64 // 本次应收
	Got   float64 // 实际扣到
	Floor float64 // 余额下限（普通扣费 0，流式透支 -MaxNegativeBalanceYuan）
}

func (e *insufficientBalanceError) Error() string {
	return "余额不足：本次应收 " + FmtMoney(e.Want, 6) + " 元，实扣 " + FmtMoney(e.Got, 6) +
		" 元，差额 " + FmtMoney(e.Want-e.Got, 6) + " 元未收（余额下限 " +
		FmtMoney(e.Floor, 6) + " 元）"
}

// balanceDebitResult 一次扣费的结果
type balanceDebitResult struct {
	// Taken 实际扣到的金额（≤ 应收）
	Taken float64
	// Full 是否足额扣到（false = 余额不足，差额由调用方按失败处理）
	Full bool
	// After 扣完之后的余额：补收路径下由 CAS 精确给出；足额路径留 0，
	// 由调用方按「读到的余额 - 应收」推算（并发下可能与库里的瞬时值有偏差，
	// 见 sweepBalance 的注释：不在这里多读一次是为了不给热路径加往返）。
	After float64
}

// creditBalance 入账：余额与赠送同一条语句原子相加
//
// grantDelta 是本次入账里计入赠送的部分（0 = 纯充值）。两列必须同一条语句
// 一起动：分两条写就存在「余额加了、赠送没加」的中间态，而钱包页正是用
// Balance - Granted 反算充值余额的，中间态会被读成「充值额虚高」。
//
// ## 为什么余额不再 GREATEST(0, …)
//
// 旧实现给入账也套了 GREATEST(floor, balance + delta)。流式透支会把余额
// 扣成负数（下限 -MaxNegativeBalanceYuan），此时任何一笔入账都会把负数
// 「抹平」成 0 —— 用户凭空多得那点透支额，且账面上看不出来。
// 入账只加不减，不需要钳位。
//
// 返回 errUserNotFound：影响行数为 0 说明这行根本不存在。资金类调用方
// （支付到账）必须据此失败，而不是把订单标成已到账。
func (a *App) creditBalance(userID int, delta, grantDelta float64) error {
	if userID <= 0 || delta <= 0 || a.DB == nil {
		return errUserNotFound
	}
	affected, _, err := a.DB.Exec(
		"UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = balance + ? "+
			"WHERE id = ?", roundTo(grantDelta, 6), roundTo(delta, 6), userID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return errUserNotFound
	}
	return nil
}

// debitBalance 扣费：条件更新 + 影响行数判定
//
// amount       本次应收（正数）
// floor        余额下限：普通扣费 0（不允许透支），流式透支 -MaxNegativeBalanceYuan
// wantGranted  本次应从赠送里扣掉的金额（0 = 用户没有可用赠送）
//
// 关键点：条件写在 WHERE 里（balance - amount >= floor），由数据库判定
// 「这份余额够不够」并在同一条语句里完成扣减。并发请求里只有一个能成功，
// 其余的拿到 affected=0，于是「十个人同时用同一份余额」在库层面不成立。
func (a *App) debitBalance(userID int, amount, floor, wantGranted float64) (balanceDebitResult, error) {
	if userID <= 0 || amount <= 0 {
		return balanceDebitResult{Full: true}, nil
	}
	if a.DB == nil {
		return balanceDebitResult{}, errUserNotFound
	}
	amount = roundTo(amount, 6)
	affected, _, err := a.DB.Exec(
		"UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?), balance = balance - ? "+
			"WHERE id = ? AND balance - ? >= ?",
		roundTo(wantGranted, 6), amount, userID, amount, floor)
	if err != nil {
		return balanceDebitResult{}, err
	}
	if affected > 0 {
		return balanceDebitResult{Taken: amount, Full: true}, nil
	}
	// 余额不足（或用户不存在）：把能收的收干净。这一步是旧实现
	// GREATEST(0, balance + delta) 在做的事，区别是**它现在会被告知失败**。
	return a.sweepBalance(userID, amount, floor, wantGranted)
}

// sweepBalance 余额不足时的补收：扣到 floor 为止
//
// ## 为什么要补收而不是直接放弃
//
// 只做「余额够就扣、不够就一分不扣」会让余额 1 元的用户发出 5 元的请求后
// **一分钱不付**（请求已经成功返回，没法事后拒绝），反复如此就是免单。
// 补收把钱收到下限为止（与旧行为一致）；差别只在于现在会返回错误说明差额。
//
// ## 为什么用 CAS（WHERE balance = ?）而不是 GREATEST 兜底
//
// 补收必须知道「到底收了多少」才能写流水。GREATEST 只给出终值（floor），
// 实扣金额算不出来，流水就又对不上账。CAS 先读现值、再以现值为条件更新，
// 抢不到就重读重试（次数很小）；赢下的那一次，实扣金额与扣后余额都是确定的。
func (a *App) sweepBalance(userID int, amount, floor, wantGranted float64) (balanceDebitResult, error) {
	for i := 0; i < balanceSweepTries; i++ {
		row, err := a.DB.QueryRow("SELECT balance FROM users WHERE id = ?", userID)
		if err != nil {
			return balanceDebitResult{}, err
		}
		if row == nil {
			return balanceDebitResult{}, errUserNotFound
		}
		bal := roundTo(floatOf(row, "balance"), 6)
		take := roundTo(bal-floor, 6)
		if take <= 0 {
			// 余额已经在下限（含被并发请求扣干）：无可补收
			return balanceDebitResult{Taken: 0, Full: false, After: bal}, nil
		}
		if take > amount {
			take = amount
		}
		grant := roundTo(wantGranted, 6)
		if grant > take {
			grant = take
		}
		affected, _, err := a.DB.Exec(
			"UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?), balance = balance - ? "+
				"WHERE id = ? AND balance = ?",
			grant, take, userID, formatFloatFixed(bal, 6))
		if err != nil {
			return balanceDebitResult{}, err
		}
		if affected == 0 {
			continue // 期间被别的请求改了余额：重读再试，绝不按旧值记流水
		}
		return balanceDebitResult{Taken: take, Full: false, After: roundTo(bal-take, 6)}, nil
	}
	return balanceDebitResult{}, errBalanceBusy
}
