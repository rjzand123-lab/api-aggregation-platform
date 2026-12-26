-- 阶段 6（计费、账本与 TokenPlan）回滚参考脚本
-- 说明：阶段 6 的迁移只做新增（9 张新表 + request_logs 可空列 + settings 标记），
-- 无破坏性 DDL。回滚只把**开关**改回旧路径：不删新表、不改历史账本、不回冲分录。
-- 执行前请先备份 settings 与相关新表（见下方提示）。
-- 与 billingv2_adapter.go（SettingBillingV2）与 migrate_grantbatch_to_tokenplan.go
-- （grantBatchLegacyConsumeSetting）保持一致。

-- 1) 备份提示（人工执行）
-- mysqldump -u<user> -p <db> settings money_accounts ledger_entries holds \
--   price_versions price_rules_v2 price_snapshots reconciliation_runs finance_anomalies \
--   token_plans token_plan_purchases token_plan_consumptions token_plan_reservations \
--   token_plan_refunds resource_pools > backup_p6_tables.sql

-- 2) 关闭新账本扣费路径：请求扣费回到旧实现（billingChargeLegacy）
--    billing_v2 为 0/缺省时 BillingCharge 走旧路径（见 logging.go:253）
INSERT INTO `settings` (`skey`, `svalue`) VALUES ('billing_v2', '0')
  ON DUPLICATE KEY UPDATE `svalue` = '0';

-- 3) 恢复旧赠送额度批次（user_grant_batches）扣费入口
--    grantbatch_legacy_consume=1 时 GrantBatchesConsume / GrantBatchAdd 恢复旧行为
INSERT INTO `settings` (`skey`, `svalue`) VALUES ('grantbatch_legacy_consume', '1')
  ON DUPLICATE KEY UPDATE `svalue` = '1';

-- 4) 可选：把每日对账日期标记清掉，让下次启用时重新执行一次对账
DELETE FROM `settings` WHERE `skey` = 'billing_v2_reconcile_day';

-- 5) 可选：若希望「旧批次迁移」在再次启用时重跑，清完成标记（分录幂等键保证不会重复入账）
--    DELETE FROM `settings` WHERE `skey` = 'grantbatch_tokenplan_migration_v1';

-- 注意：
--   - 不要 DROP 阶段 6 新表；不要删 ledger_entries / balance_logs_v2 的任何行；
--     账本是只增不改不删的审计记录（p6 §3.2/§8）。
--   - 不要回写 users.balance：它由账本镜像同步，回退后旧路径直接读写它。
--   - 重新启用时把 billing_v2 置 '1' 即可；此前产生的分录/持有单会被对账与
--     恢复 Worker 继续处理（不一致会落 finance_anomalies）。
