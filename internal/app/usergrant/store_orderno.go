// 额度批次与订单的关联列（order_no）的写入（2026-12-07）。
//
// ## 为什么需要这一列
//
// 退款要回答「这笔订单买到的到底是哪一份额度」，才能按该批次的已用比例
// 折算可退金额。原本批次与订单只靠 remark 里一句给人看的
// 「订单 YQ... 购买商品#12「中级包」」相连 —— 那是一句话，不是查询条件。
//
// ## 为什么写入要带降级
//
// 迁移是「单条失败仅告警、不阻断启动」（app/migrate_part3.go），线上一定
// 存在「代码已是新版、列还没加上」的窗口。那个窗口里若无条件写 order_no，
// INSERT 会报 1054（Unknown column）→ **所有额度包发放失败**：
// 用户付了钱拿不到货，且发货侧只看到一条「额度包发放失败」的日志。
//
// 降级策略与 app/payorder_schema_guard.go 同一取向：
//
//	有列   → 写订单号，退款可自动关联
//	无列   → 退回旧 INSERT：丢关联（退款时转人工核定），发放照常
//
// 探测用「试一次带列的 INSERT，遇到 1054 就记住并改走旧语句」而不是查
// information_schema：发包是低频路径，但多一次元数据查询没有必要，
// 而 1054 只会在窗口期出现一次，代价是一次多余的重试。
package usergrant

import (
	"strings"
	"sync/atomic"
)

// order_no 列的存在性（进程内记住，避免窗口期每次发包都多试一次）
const (
	orderNoUnknown int32 = 0
	orderNoExists  int32 = 1
	orderNoMissing int32 = 2
)

var orderNoColState atomic.Int32

// insertBatchWithOrderNo 带订单号的 INSERT（列已存在时使用）
const insertBatchWithOrderNo = `INSERT INTO user_extra_grant_batches
	(user_id, tier_mask, token_limit, token_used, deduct_mode, kind, expire_at, enabled, remark,
	 token_limit_hit, token_limit_miss, token_limit_out,
	 token_used_hit, token_used_miss, token_used_out, order_no)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// insertBatchLegacy 旧 INSERT（order_no 列不存在时的降级路径）
//
// 与 2026-12-06 之前逐字一致：少写一个关联列，其余行为不变。
const insertBatchLegacy = `INSERT INTO user_extra_grant_batches
	(user_id, tier_mask, token_limit, token_used, deduct_mode, kind, expire_at, enabled, remark,
	 token_limit_hit, token_limit_miss, token_limit_out,
	 token_used_hit, token_used_miss, token_used_out)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// AddBatchRow 写一行额度批次（自动按 order_no 列是否存在降级）
//
// 参数是 AddBatch 已经归一化好的值（enabled 0/1、expire nil 或字符串）。
// 调用方负责在成功后失效缓存。
func (s *Store) AddBatchRow(g *Grant, expire any, enabled int) error {
	args := []any{
		g.UserID, g.TierMask, mirrorLimit(g), g.TokenUsed, int(g.DeductMode),
		NormalizeGrantKind(g.Kind), expire, enabled, truncate(g.Remark, 200),
		g.TokenLimitHit, g.TokenLimitMiss, g.TokenLimitOut,
		g.TokenUsedHit, g.TokenUsedMiss, g.TokenUsedOut,
	}
	if orderNoColState.Load() != orderNoMissing {
		withNo := append(append([]any{}, args...), nilIfEmptyStr(g.OrderNo))
		_, _, err := s.DB.Exec(insertBatchWithOrderNo, withNo...)
		if err == nil {
			orderNoColState.Store(orderNoExists)
			return nil
		}
		if !isUnknownColumnErr(err) {
			return err
		}
		// 列还没加上：记住并降级，这一次立刻改走旧语句
		orderNoColState.Store(orderNoMissing)
	}
	_, _, err := s.DB.Exec(insertBatchLegacy, args...)
	return err
}

// nilIfEmptyStr 空串转 nil（order_no 是可空列，空串会让「是否已关联」的判据
// 变成两套：IS NULL 与 = ”。统一写 NULL，查询侧只判一种）
func nilIfEmptyStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// isUnknownColumnErr 是否为「列不存在」（MySQL 1054）
//
// 与 app/paydeliver_record.go 的 isDuplicateRowErr 同口径：本项目用自研
// mydb，拿不到 typed error，只能按报文匹配。
func isUnknownColumnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "error 1054") || strings.Contains(msg, "unknown column")
}
