// 资金审计账本的历史回填（balance_audit_logs）。
//
// 背景：账本是 2026-11-27 新增的，之前的资金事件只存在于 balance_logs。
// 而 balance_logs 按 balance_log_retain_days（默认 7~15 天）自动清理，
// 不回填的话「历史上他兑换过什么」会随时间彻底消失。
//
// 回填范围：balance_logs 里所有**资金事件**类型：
//
//	checkin→checkin  redeem→redeem  adjust→adjust  grant→checkin(签到奖励)
//
// 刻意**不回填** consume（模型调用消费）：账本的定位就是「把消费排除掉，
// 让资金事件不被淹没」。把几千条消费搬进来等于自毁设计目的。
//
// 回填时「变动前」的算法：
//   历史流水只存了 balance_after 与 grant_part，没存变动前的三项构成。
//   因此按「变动后 = 变动前 + 本次变动」反推：
//     balance_before = balance_after - amount
//     granted_before = granted_after - grant_part(带符号)
//     granted_after 只能近似为「该条记录的 grant_part 在变动后的累计效果」，
//     无法精确复原——历史数据没有存那一刻的赠送总额。
//
//   处理方式：granted_before/after 用 grant_part 直接推出（能推出的部分），
//   topup 用 balance - granted 反算。**宁可标出「历史回填」也不编造精度**：
//   回填记录的 remark 会带「历史回填」前缀，管理员看到就知道该行的
//   赠送快照是近似值，不是当时精确值。
//
// 幂等：以 balance_log_id 唯一判定，已回填过的流水不会重复插入。
package app

import (
	"log"
	"strings"
)

// 回填批大小：一次处理多少条，避免大库一次性拉全部流水占满内存
const auditBackfillBatch = 500

// AuditBackfillFromBalanceLogs 从 balance_logs 回填资金事件到审计账本
//
// 返回实际回填条数。可重复调用（幂等）。
func (a *App) AuditBackfillFromBalanceLogs() int {
	if a.DB == nil {
		return 0
	}
	if !a.tableExists("balance_audit_logs") {
		return 0
	}

	// 只取资金事件；用 id 游标分批，避免 OFFSET 深翻页
	lastID := int64(0)
	total := 0
	for {
		rows, err := a.DB.Query(
			`SELECT id, user_id, type, amount, balance_after, grant_part, remark, operator, created_at
			 FROM balance_logs
			 WHERE id > ? AND type IN ('checkin','redeem','adjust','grant','convert')
			 ORDER BY id ASC LIMIT ?`, lastID, auditBackfillBatch)
		if err != nil {
			log.Printf("审计回填：读 balance_logs 失败: %v", err)
			return total
		}
		if len(rows) == 0 {
			return total
		}
		for _, r := range rows {
			logID := int64(intOf(r, "id"))
			lastID = logID

			// 已回填过就跳过（幂等核心）
			if exist, _ := a.DB.QueryRow(
				"SELECT id FROM balance_audit_logs WHERE balance_log_id = ? LIMIT 1", logID); exist != nil {
				continue
			}

			uid := intOf(r, "user_id")
			if uid <= 0 {
				continue
			}
			typ := auditTypeOfLog(strOf(r, "type"))
			if typ == "" {
				continue
			}

			amount := roundTo(floatOf(r, "amount"), 6)
			balAfter := roundTo(floatOf(r, "balance_after"), 6)
			balBefore := roundTo(balAfter-amount, 6)
			if balBefore < 0 {
				balBefore = 0 // 被 clamp 到 0 的扣费，反推会得到负数
			}

			// grant_part 是「本次涉及赠送的绝对值」，带符号还原：
			//   入账 → 赠送增加 grant_part；扣减 → 赠送减少 grant_part
			grantPart := roundTo(floatOf(r, "grant_part"), 6)
			if amount < 0 {
				grantPart = -grantPart
			}
			grantAfter := roundTo(maxFloat(0, grantPart), 6)
			if grantAfter > balAfter {
				grantAfter = balAfter
			}
			grantBefore := roundTo(maxFloat(0, grantAfter-grantPart), 6)
			if grantBefore > balBefore {
				grantBefore = balBefore
			}

			remark := strOf(r, "remark")
			// 卡密号从 remark（"卡密兑换 XXXXXXXX"）里解析出来存进 ref_id：
			// redeem_codes 表可被管理员删除，但账本永久留存，靠这个字段事后能搜到。
			refType, refID := auditRefOf(strOf(r, "type"), remark)

			a.AuditWrite(AuditEvent{
				UserID: uid,
				Type:   typ,
				Amount: amount,
				Before: BalanceSnapshot{
					Balance: balBefore,
					Granted: grantBefore,
					Topup:   roundTo(maxFloat(0, balBefore-grantBefore), 6),
				},
				After: BalanceSnapshot{
					Balance: balAfter,
					Granted: grantAfter,
					Topup:   roundTo(maxFloat(0, balAfter-grantAfter), 6),
				},
				Remark:       "历史回填（赠送快照为近似值）：" + remark,
				Operator:     strOf(r, "operator"),
				RefType:      refType,
				RefID:        refID,
				BalanceLogID: logID,
				// 必须用流水原始时间：否则账本里所有历史事件都显示成迁移那一刻
				CreatedAt: strOf(r, "created_at"),
			})
			total++
		}
	}
}

// auditTypeOfLog balance_logs.type → 审计账本 type
//
// grant 归到 checkin：目前 grant 类型只用于「每日签到奖励」（见 redeem.go
// 的 CheckinDo）。若将来出现其它 grant 来源，应改用更具体的判定而不是
// 让这里模糊化。
func auditTypeOfLog(logType string) string {
	switch logType {
	case "checkin":
		return AuditTypeCheckin
	case "redeem":
		return AuditTypeRedeem
	case "adjust":
		return AuditTypeAdjust
	case "convert":
		return AuditTypeConvert
	case "grant":
		return AuditTypeCheckin
	default:
		return ""
	}
}

// auditRefOf 从流水类型与备注推出「关联对象」，供账本 ref_type/ref_id 使用
//
// 目前只有卡密兑换有可定位的关联对象（卡密号），其余留空。
// 卡密备注格式固定为「卡密兑换 <CODE>」（见 redeem_part2.go）。
func auditRefOf(logType, remark string) (string, string) {
	if logType != "redeem" {
		return logType, ""
	}
	const prefix = "卡密兑换 "
	if strings.HasPrefix(remark, prefix) {
		code := strings.TrimSpace(remark[len(prefix):])
		if code != "" {
			return "redeem_code", code
		}
	}
	return "redeem_code", ""
}
