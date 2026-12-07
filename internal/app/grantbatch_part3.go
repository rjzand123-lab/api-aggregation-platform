// 本文件由 grantbatch.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**赠送额到期的唯一结算点**——把「到期」这件事在资金层真正执行掉。
//
// 「到期怎么扣钱」的公共实现（事务内扣减 + 流水）与「无批次历史数据」的
// 入口拆在 grantbatch_expiry.go：本文件只管批次口径的结算，那个文件管
// 扣减原语与历史口径，两边职责不同，混在一处会超过 200 行目标线。
package app

import (
	"log"

	"aiapigo/internal/mydb"
)

// expiredBatch 一条待结算的过期批次（清算时用它做 CAS 幂等）
type expiredBatch struct {
	id     int64
	remain float64
}

// expireGrantBatchesInto 结算已到期的赠送批次，返回本次真实从余额扣掉的金额
//
// ## 2026-12-07 修（审查 #1，资损级）
//
// 旧实现只把 users.granted_balance 减掉（本文件原第 17 行、balance.go 原
// 第 50/64 行），balance 一分没动。而余额门与钱包读的都是 balance，于是
// 「到期那一刻」等于把未用完的赠送额**自动转正成充值余额**：用户拿 10 元
// 7 天卡密，第 8 天钱包显示「充值余额 10 元」，可以无限期消费。而「赠送转
// 充值」在余额互转功能里是需要管理员明确操作的动作，这里不该免费执行。
//
// 现在一次结算做三件事（同一事务）：
//
//	① 过期批次 remain 清零
//	② granted_balance 与 balance **同一条语句**一起减（钳 0，不扣成负数）
//	③ 写一条 balance_logs(type=grant_expire) 流水
//
// 事务外再补一条资金审计账本（AuditTypeGrantExp）——全仓此前从未写过这个
// 枚举，所以资金看板上「赠送到期」这条扣减一直是隐形的。
//
// ## 幂等：同一批重复跑不重复扣
//
// 三道闸，任何一道都足以挡住重复扣减：
//
//	① 只挑 remain > 0 且 expire_at <= now 的批次
//	② 清零用 CAS：SET remain = 0 WHERE id = ? AND remain = <刚读到的值>，
//	   影响行数为 1 才算「这批由我结算」，否则说明并发/上一次已清过
//	③ 扣减金额只累加 CAS 成功的批次之和——没抢到的一分不算
//
// ## 为什么整个过程包在一个事务里
//
// 批次清零、余额扣减、流水写入必须同成同败。崩在中间会留下两种坏账：
// 批已清零而余额未减（用户白得额度）、余额已减而流水没写（对账无据）。
// 事务内只碰这三张表，且**不调用任何 a.DB 方法**——跨连接会与自己的行锁互等。
//
// ## 余额钳 0 而不是允许负数
//
// 到期回收的是平台**白给**的额度，不该把用户自己充的钱扣成负数；余额已被
// 消费到 0 时最多扣到 0，剩余差额是平台要承担的坏账（历史 drift）。
func (a *App) expireGrantBatchesInto(userID int) float64 {
	if userID <= 0 || a.DB == nil {
		return 0
	}
	now := a.Now()
	pend := make([]expiredBatch, 0, 4)
	for _, b := range a.GrantBatches(userID) {
		if b.ExpireAt == nil || b.Remain <= 0 || b.ExpireAt.After(now) {
			continue
		}
		pend = append(pend, expiredBatch{id: b.ID, remain: roundTo(b.Remain, 6)})
	}
	if len(pend) == 0 {
		return 0
	}
	before := a.SnapshotOf(userID)
	burned := 0.0
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		sum := 0.0
		for _, p := range pend {
			affected, _, err := tx.Exec(
				"UPDATE user_grant_batches SET remain = 0 WHERE id = ? AND user_id = ? AND remain = ?",
				p.id, userID, formatFloatFixed(p.remain, 6))
			if err != nil {
				return err
			}
			if affected > 0 {
				sum = roundTo(sum+p.remain, 6)
			}
		}
		if sum <= 0 {
			return nil
		}
		if _, err := deductGrantedExpiryInTx(tx, userID, sum, false); err != nil {
			return err
		}
		burned = sum
		return nil
	})
	if err != nil {
		log.Printf("[billing] 赠送到期结算失败 user=%d 批次=%v: %v（未清零也未扣余额，下次读钱包会重试）",
			userID, pend, err)
		return 0
	}
	if burned <= 0 {
		return 0
	}
	// 事务外：同步「赠送到期时间」展示字段 + 补资金审计账本（旁路，失败只打日志）
	a.syncGrantedExpireAt(userID)
	a.AuditWrite(AuditEvent{
		UserID: userID, Type: AuditTypeGrantExp, Amount: -burned,
		Before: before, After: a.SnapshotOf(userID),
		Remark:   "赠送到期：" + FmtMoney(burned, 6) + " 元未使用额度失效（已从余额扣减）",
		Operator: "system", RefType: "grant_batch",
	})
	return burned
}

// grantBatchSourceOf 流水类型 → 批次来源标记
func grantBatchSourceOf(typ string) string {
	switch typ {
	case "redeem":
		return GrantBatchSourceRedeem
	case "checkin":
		return GrantBatchSourceCheckin
	}
	return GrantBatchSourceGrant
}
