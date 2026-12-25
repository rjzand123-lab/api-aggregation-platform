-- 阶段 4 结构回滚脚本（智能调度与会话管理）。
-- 只回退「新表 + 新增列 + 新增索引 + 迁移标记」，不删任何既有列/数据。
-- 执行前必须先备份（至少 api_sources/source_keys/request_logs/settings/circuit_breaker_state/dispatch_decisions/session_bindings/health_checks）：
--   mysqldump -u<user> -p <db> api_sources source_keys request_logs settings circuit_breaker_state dispatch_decisions session_bindings health_checks > p4-backup.sql
-- 回滚前先做配置级回退：dispatch_engine=legacy、dispatch_circuit_enabled=0、dispatch_health_check_enabled=0（见 §8.3）。
-- 说明：回滚后重新启动新二进制会再跑幂等迁移把结构加回来；旧二进制不认新表新列，无影响。
-- 顺序：先删索引与新增列（ALTER 会重建表，尽量避开高峰），再删 4 张新表，最后清迁移标记键。

-- ---- 1. 删除新增索引与新增列（request_logs / source_keys / api_sources）----
ALTER TABLE `request_logs`
  DROP KEY `idx_session_id`,
  DROP COLUMN `dispatch_decision_id`,
  DROP COLUMN `session_id`,
  DROP COLUMN `dispatch_strategy`;

ALTER TABLE `source_keys`
  DROP COLUMN `cooldown_until`,
  DROP COLUMN `cooldown_reason`,
  DROP COLUMN `cooldown_hits`;

ALTER TABLE `api_sources`
  DROP COLUMN `consecutive_fail`,
  DROP COLUMN `cooldown_hits`;

-- ---- 2. 清理迁移标记键（使下次启动能重新执行幂等迁移）----
DELETE FROM `settings` WHERE `skey` IN ('schema_migration_version', 'p4_backfill_v1');

-- ---- 3. 删除阶段 4 新建的 4 张表（数据一并丢弃）----
DROP TABLE IF EXISTS `health_checks`;
DROP TABLE IF EXISTS `session_bindings`;
DROP TABLE IF EXISTS `dispatch_decisions`;
DROP TABLE IF EXISTS `circuit_breaker_state`;
