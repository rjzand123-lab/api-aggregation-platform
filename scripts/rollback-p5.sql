-- 阶段 5（上下文与思考参数中心化）回滚参考脚本
-- 说明：迁移只做新增（3 张表 + request_logs 7 列），无数据语义变更。
-- 回滚只删除本阶段新增对象；执行前请先备份相关表。
-- 与 migrate_context_center.go 保持一致。

-- 1) 备份提示（人工执行）
-- mysqldump -u<user> -p <db> token_estimators model_capabilities raw_requests > backup_p5_tables.sql

-- 2) 删除本阶段新增的 request_logs 诊断列
ALTER TABLE `request_logs`
  DROP COLUMN `est_prompt_tokens`,
  DROP COLUMN `est_completion_tokens`,
  DROP COLUMN `est_estimator_id`,
  DROP COLUMN `thinking_spec_json`,
  DROP COLUMN `thinking_downgrade`,
  DROP COLUMN `context_trim_json`,
  DROP COLUMN `context_budget_json`;

-- 3) 删除本阶段新增的 3 张表
DROP TABLE IF EXISTS `raw_requests`;
DROP TABLE IF EXISTS `model_capabilities`;
DROP TABLE IF EXISTS `token_estimators`;

-- 4) 回滚后建议清理阶段 5 回填标记，便于再次迁移时重新回填
DELETE FROM `settings` WHERE `skey` = 'p5_backfill_v1';
