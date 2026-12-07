// 额度批次与订单的关联：查询、作废、历史回填（2026-12-07）。
//
// ## 为什么需要「作废批次」这一步
//
// 退款通过后如果只把订单标成 REFUNDED，用户手上那份额度仍然有效——
// 等于「钱退了、货还留着」，这是双重损失，而且是静默的（没有任何指标异常）。
// 所以审核通过的三件事必须在**同一个事务**里做完：
//
//	① 退款单 PENDING → APPROVED
//	② 订单 PAID → REFUNDED
//	③ 该批次剩余额度清零 + 停用 + remark 追加「已退款」
//
// ## 为什么清零是「已用 := 上限」而不是物理删除批次
//
// 删除会把「这一批曾经发过、退过多少钱」的证据一起删掉，事后无法对账。
// 写成已用=上限后：PartRemain/RemainingTokens 恒为 0（额度真的没了），
// enabled=0 挡住后续扣减，remark 上留着退款标记，行本身还在。
package app

import (
	"aiapigo/internal/app/usergrant"
)

// refundBatchCols 读取批次行的列清单（与 usergrant 的 store 保持同一口径）
//
// order_no 不在列清单里：它只用于 WHERE 条件，退款流程不回读它
// （回读没有用途，而多读一列就多一处「列不存在」的失败面）。
const refundBatchCols = "id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark, " +
	"token_limit_hit, token_limit_miss, token_limit_out, token_used_hit, token_used_miss, token_used_out"

// refundBatchHasOrderNo 批次表是否已有 order_no 列
//
// 迁移是「单条失败仅告警、不阻断启动」（migrate_part3.go），所以线上存在
// 「代码已是新版、列还没加上」的窗口。那个窗口里若在 INSERT 里无条件引用
// order_no，写入会报 1054 → **所有额度包发放失败**（用户付了钱拿不到货）。
// 探测失败一律当「没有该列」：退回旧语句只丢关联，发放照常。
func (a *App) refundBatchHasOrderNo() bool {
	if a == nil || a.DB == nil {
		return false
	}
	return a.columnExists("user_extra_grant_batches", "order_no")
}

// RefundBatchByOrder 按订单号找该订单发放的额度批次（找不到返回 nil）
//
// 只按 (user_id, order_no) 查，不按商品/时间猜：退款是资金动作，
// 猜错批次就等于拿别人的额度去折算这笔钱的可退比例。
//
// 已停用/已过期的批次**照样返回**：它们恰恰要参与折算（已过期且未使用
// 是「不退」的人工判断理由，不是「查不到批次」）。
func (a *App) RefundBatchByOrder(userID int, outTradeNo string) *usergrant.Grant {
	if a == nil || a.DB == nil || userID <= 0 || outTradeNo == "" {
		return nil
	}
	if !a.refundBatchHasOrderNo() {
		return nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+refundBatchCols+" FROM user_extra_grant_batches "+
			"WHERE user_id = ? AND order_no = ? ORDER BY id ASC LIMIT 1", userID, outTradeNo)
	if err != nil || row == nil {
		return nil
	}
	return grantFromRowForRefund(row)
}

// grantFromRowForRefund 批次行 → usergrant.Grant
//
// 不直接复用 usergrant 包里的 grantFromRow：它是包私有的，而这里需要
// 一个「只读某一批、且容忍列缺失」的轻量映射。字段语义与 store.go
// 的同名映射逐字一致（缺列 → 0 → 自动落进历史包分支，方向是沿用旧口径）。
func grantFromRowForRefund(row map[string]any) *usergrant.Grant {
	if row == nil {
		return nil
	}
	return &usergrant.Grant{
		ID:             intOf(row, "id"),
		UserID:         intOf(row, "user_id"),
		TierMask:       intOf(row, "tier_mask"),
		TokenLimit:     int64Of(row, "token_limit"),
		TokenUsed:      int64Of(row, "token_used"),
		TokenLimitHit:  int64Of(row, "token_limit_hit"),
		TokenLimitMiss: int64Of(row, "token_limit_miss"),
		TokenLimitOut:  int64Of(row, "token_limit_out"),
		TokenUsedHit:   int64Of(row, "token_used_hit"),
		TokenUsedMiss:  int64Of(row, "token_used_miss"),
		TokenUsedOut:   int64Of(row, "token_used_out"),
		DeductMode:     usergrant.NormalizeDeductMode(intOf(row, "deduct_mode")),
		Kind:           usergrant.NormalizeGrantKind(strOf(row, "kind")),
		Enabled:        intOf(row, "enabled") == 1,
		Remark:         strOf(row, "remark"),
		ExpireAt:       strOf(row, "expire_at"),
	}
}

// refundVoidBatchTxSQL 作废批次的 UPDATE（事务内执行）
//
// 分项包的「已用」三项也一起顶到上限：只写单列 token_used 的话，
// PartRemain 仍按三项算剩余，额度没真的没掉。
//
// remark 用 CONCAT 追加而不是覆盖：备注里原有的商品与订单号是对账线索，
// 覆盖掉就再也查不到这一批是什么时候、因为哪笔退款作废的。
const refundVoidBatchTxSQL = "UPDATE user_extra_grant_batches SET " +
	"token_used = token_limit, " +
	"token_used_hit = GREATEST(token_used_hit, token_limit_hit), " +
	"token_used_miss = GREATEST(token_used_miss, token_limit_miss), " +
	"token_used_out = GREATEST(token_used_out, token_limit_out), " +
	"enabled = 0, " +
	"remark = LEFT(CONCAT(remark, ?), 200) " +
	"WHERE id = ?"

// refundVoidMark 作废时追加到批次备注的标记
func refundVoidMark(now string) string {
	return " [已退款 " + now + "]"
}
