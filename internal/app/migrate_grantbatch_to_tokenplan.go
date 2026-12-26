// 阶段 6 任务 6.12：旧 `grantbatch`（user_grant_batches，赠送额度批次）迁移到新账本体系，并关闭旧扣费入口。
// 路径：一次性「调整分录」（entry_type='adjust'）而不是「套餐实例」——旧批次是金额，可 1:1 转成可用余额；转套餐要按模型/价格
// 换算 token 会引入失真。幂等键 adjust:grantbatch:<userID>:<batchID>（一个旧批次 = 一条分录 = 一个唯一键）。user_id <= 0 /
// remain <= 0 跳过；expire_at 非空且不晚于 now 跳过（过期额度迁成余额等于送钱）；其余写 adjust 正向分录（amount_u = money.Micro(remain)）。
// 旧表 user_grant_batches 只读保留。详见 ADR 0006 §11。
package app

import (
	"encoding/json"
	"log"
	"time"

	"aiapigo/internal/app/billingv2"
	"aiapigo/internal/app/money"
	"aiapigo/internal/mydb"
)

// 旧批次迁移相关的 settings 键
const (
	// grantBatchMigrationMarkKey 迁移完成标记（"1" = 已把所有旧批次过一遍）
	grantBatchMigrationMarkKey = "grantbatch_tokenplan_migration_v1"
	// grantBatchLegacyConsumeSetting 旧批次扣费入口开关（"1" 开 / "0" 关，缺省 "1"）
	grantBatchLegacyConsumeSetting = "grantbatch_legacy_consume"
	// grantBatchMigrateIdempotencyPrefix 分录幂等键前缀（后接 userID:batchID）
	grantBatchMigrateIdempotencyPrefix = "adjust:grantbatch:"
	// grantBatchMigrateOperator 迁移分录的操作人标记
	grantBatchMigrateOperator = "migrate:grantbatch"
)

// runGrantBatchMigration 迁移入口的日志收敛封装：供 RunMigrations 的两个
// 分支调用。失败只记日志、不中断启动（下次启动重试）；幂等由完成标记与
// 分录幂等键共同保证，重复调用安全。
func (a *App) runGrantBatchMigration() {
	res, err := a.MigrateGrantBatchToTokenPlan()
	if err != nil {
		log.Printf("migrate: 旧批次迁移失败（下次启动重试）: %v", err)
		return
	}
	if res.Migrated > 0 || res.Marked {
		log.Printf("migrate: 旧批次已迁移 %d 笔（跳过 %d，已迁 %d），本次累计 %d µ 元",
			res.Migrated, res.Skipped, res.Existing, res.AmountU)
	}
}

// GrantBatchLegacyConsumeEnabled 旧 grantbatch 扣费入口是否还启用
//
// settings 未配置时按缺省值 "1"（历史行为），迁移完成后会被置为 "0"；
// 回滚时把该 setting 改回 "1" 即可恢复旧入口。
func (a *App) GrantBatchLegacyConsumeEnabled() bool {
	if a == nil {
		return true
	}
	return a.SettingGet(grantBatchLegacyConsumeSetting, "1") == "1"
}

// GrantBatchMigrateResult 一次迁移运行的结果（测试与日志用）
type GrantBatchMigrateResult struct {
	Migrated int64 // 本次新写入的调整分录数
	Skipped  int64 // 本次跳过的批次数（remain<=0 / 已过期）
	Existing int64 // 命中幂等键（之前已迁移过）的批次数
	AmountU  int64 // 本次迁移的剩余额度合计（µ 元）
	Marked   bool  // 本次是否写入了完成标记
}

// grantBatchMigrateRow 一行待迁移的旧批次
type grantBatchMigrateRow struct {
	id      int64
	userID  int64
	remainU int64
	meta    string
}

// MigrateGrantBatchToTokenPlan 把旧 user_grant_batches 的剩余额度迁移为新账本
// 调整分录（幂等）。
//
// 返回 (结果, 错误)。错误非 nil 表示本轮未完成（不写完成标记，下次启动重试）；
// 已写入的分录因幂等键唯一不会重复。
func (a *App) MigrateGrantBatchToTokenPlan() (GrantBatchMigrateResult, error) {
	var res GrantBatchMigrateResult
	if a == nil || a.DB == nil || a.SettingGet(grantBatchMigrationMarkKey, "") == "1" {
		return res, nil
	}
	if !a.tableExists("user_grant_batches") {
		// 表还不存在（安装早期）：结构迁移跑完后再来
		return res, nil
	}
	// 用 mydbPoolDB 适配 *mydb.Pool 到 billingv2.DB（billingv2 内部同名适配未导出）：
	// 查询/写入与真实库同一套 SQL
	res, err := grantBatchMigrateCore(mydbPoolDB{a.DB}, a.Now(), a.locOrUTC())
	if err != nil {
		return res, err
	}
	// 收尾：写完成标记并关闭旧入口开关
	if err := a.SettingPut(grantBatchMigrationMarkKey, "1"); err != nil {
		return res, err
	}
	if err := a.SettingPut(grantBatchLegacyConsumeSetting, "0"); err != nil {
		return res, err
	}
	res.Marked = true
	return res, nil
}

// grantBatchMigrateCore 迁移核心（不依赖 App，便于用内存 DB 单测）。
//
// 调用方（MigrateGrantBatchToTokenPlan）负责：表存在检查、完成标记与关闭旧入口开关。
// db 用 billingv2.DB 接口（*mydb.Pool 与测试内存实现都满足）：Query 读旧表、Adjust 写分录（幂等键唯一）、EnsureAccount 幂等建行。
// 返回的 res.Existing 计入命中幂等键的批次；err 非 nil 时调用方不得写完成标记。
func grantBatchMigrateCore(db billingv2.DB, now time.Time, loc *time.Location) (GrantBatchMigrateResult, error) {
	var res GrantBatchMigrateResult
	if db == nil {
		return res, nil
	}
	if loc == nil {
		loc = time.UTC
	}
	rows, err := db.Query(
		"SELECT id, user_id, remain, source, remark, expire_at FROM user_grant_batches " +
			"WHERE remain > 0 ORDER BY id ASC")
	if err != nil {
		return res, err
	}
	store := billingv2.NewStoreWith(db)
	store.SetClock(func() time.Time { return now })

	batchRows := make([]grantBatchMigrateRow, 0, len(rows))
	for _, r := range rows {
		g := grantBatchMigrateRow{
			id:     int64Of(r, "id"),
			userID: int64Of(r, "user_id"),
		}
		if g.id <= 0 || g.userID <= 0 {
			continue
		}
		remain := roundTo(floatOf(r, "remain"), 6)
		u, perr := money.Micro(formatFloatFixed(remain, 6))
		if perr != nil || u <= 0 {
			res.Skipped++
			continue
		}
		g.remainU = u
		if s := strOf(r, "expire_at"); s != "" {
			if t, terr := time.ParseInLocation("2006-01-02 15:04:05", s, loc); terr == nil && !t.After(now) {
				// 已过期但旧过期扫描还没清零：旧口径下这份额度不可用，不迁移
				res.Skipped++
				continue
			}
		}
		meta := map[string]any{
			"batch_id": g.id,
			"source":   strOf(r, "source"),
			"remark":   strOf(r, "remark"),
			"amount_u": u,
		}
		if b, merr := json.Marshal(meta); merr == nil {
			g.meta = string(b)
		}
		batchRows = append(batchRows, g)
	}

	// 只为涉及的 user 建账户（EnsureAccount 幂等）
	acctByUser := map[int64]int64{}
	for _, g := range batchRows {
		key := grantBatchMigrateIdempotencyKey(g.userID, g.id)
		// 已迁移（幂等键已存在）则跳过，不改余额
		if e, eerr := store.GetEntryByKey(key); eerr == nil && e != nil {
			res.Existing++
			continue
		}
		acctID, ok := acctByUser[g.userID]
		if !ok {
			acc, eerr := store.EnsureAccount("user", g.userID)
			if eerr != nil {
				return res, eerr
			}
			acctID = acc.ID
			acctByUser[g.userID] = acctID
		}
		_, created, eerr := store.Adjust(billingv2.AdjustInput{
			AccountID:      acctID,
			EntryType:      billingv2.EntryAdjust,
			AmountU:        g.remainU,
			IdempotencyKey: key,
			RequestID:      "grantbatch:" + itoa64(g.id),
			MetaJSON:       g.meta,
			Operator:       grantBatchMigrateOperator,
		})
		if eerr != nil {
			return res, eerr
		}
		if created {
			res.Migrated++
			res.AmountU += g.remainU
		} else {
			res.Existing++
		}
	}
	return res, nil
}

// grantBatchMigrateIdempotencyKey 某旧批次的调整分录幂等键
func grantBatchMigrateIdempotencyKey(userID, batchID int64) string {
	return grantBatchMigrateIdempotencyPrefix + itoa64(userID) + ":" + itoa64(batchID)
}

// mydbPoolDB 把 *mydb.Pool 适配成 billingv2.DB（*mydb.Pool 本身不满足接口的
// Query/Exec 签名，billingv2 内部用 mydbDB 包了一层但未导出；这里做一个等价适配）。
type mydbPoolDB struct{ p *mydb.Pool }

func (m mydbPoolDB) Tx(fn func(tx billingv2.Tx) error) error {
	return m.p.Tx(func(tx *mydb.Tx) error { return fn(tx) })
}

func (m mydbPoolDB) Query(sql string, args ...any) ([]map[string]any, error) {
	return m.p.Query(sql, args...)
}

func (m mydbPoolDB) Exec(sql string, args ...any) (int64, int64, error) {
	return m.p.Exec(sql, args...)
}
