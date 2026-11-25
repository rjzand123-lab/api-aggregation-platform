// 额外额度：老表 → 新表的一次性数据搬迁（幂等）。
//
// 背景：user_extra_grants（user_id 唯一键，一个用户一份）已被
// user_extra_grant_batches（一个用户多份）取代。
//
// 为什么必须搬：老库里的额度是管理员真实发放过的权益，直接弃用等于
// 单方面取消用户已获得的额度——那是数据事故，不是升级。
//
// 搬迁规则：
//
//	老表每一行 → 新表一行（id/user_id/tier_mask/token_limit/token_used/
//	             deduct_mode/expire_at/enabled 原样搬过去）
//
// 幂等保证：
//
//	只搬「新表里还没有任何该用户记录」的用户。
//	理由：如果该用户在新表已有数据，说明升级后已经用过新入口发额度，
//	此时再搬老行会产生一份「幽灵额度」（管理员早就忘了它的存在），
//	比漏搬更危险。漏搬可以由管理员手工补，幽灵额度则会凭空多送权限。
//
// 老表**不删除**：保留为审计依据（升级前的原始配置）。运行期不再读写它。
package app

import (
	"log"
)

// GrantBatchMigrateExtra 把 user_extra_grants 的存量数据搬到 user_extra_grant_batches
//
// 只在结构迁移全部成功时调用（见 RunMigrations），保证新表一定存在。
func (a *App) GrantBatchMigrateExtra() {
	if a.DB == nil {
		return
	}
	// 老表不存在（全新安装）：无需搬迁
	if !a.tableExists("user_extra_grants") {
		return
	}

	rows, err := a.DB.Query(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled
		 FROM user_extra_grants`)
	if err != nil {
		log.Printf("migrate: 读老额外额度表失败（跳过搬迁）: %v", err)
		return
	}
	if len(rows) == 0 {
		return
	}

	moved, skipped := 0, 0
	for _, r := range rows {
		uid := intOf(r, "user_id")
		if uid <= 0 {
			continue
		}
		// 新表已有该用户的记录 → 不搬（见文件头「幂等保证」）
		exist, _ := a.DB.QueryRow(
			"SELECT id FROM user_extra_grant_batches WHERE user_id = ? LIMIT 1", uid)
		if exist != nil {
			skipped++
			continue
		}
		var expire any
		if v := strOf(r, "expire_at"); v != "" {
			expire = v
		}
		_, _, err := a.DB.Exec(
			`INSERT INTO user_extra_grant_batches
				(user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, remark)
			 VALUES (?,?,?,?,?,?,?,?)`,
			uid,
			intOf(r, "tier_mask"),
			intOf(r, "token_limit"),
			intOf(r, "token_used"),
			intOf(r, "deduct_mode"),
			expire,
			intOf(r, "enabled"),
			"升级前存量额度（自 user_extra_grants 搬迁）")
		if err != nil {
			log.Printf("migrate: 搬迁用户 %d 的额外额度失败: %v", uid, err)
			continue
		}
		moved++
	}
	if moved > 0 || skipped > 0 {
		log.Printf("migrate: 额外额度搬迁完成（迁移 %d 条，跳过 %d 条已存在）", moved, skipped)
	}
}
