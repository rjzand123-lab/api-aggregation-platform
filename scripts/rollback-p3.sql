-- 阶段 3 结构回滚脚本（模型中心与供应商账号体系）。
-- 只回退「新表 + 新增列 + 新增索引」，不删任何既有列/数据。
-- 执行前必须先备份（至少 providers/api_sources/source_keys/request_logs/model_alias_bindings）：
--   mysqldump -u<user> -p <db> providers api_sources source_keys request_logs model_alias_bindings > p3-backup.sql
-- 说明：回滚后重新启动服务会再跑幂等迁移把结构加回来；数据层不删已回填的绑定行。
-- 顺序：先删索引与新增列（ALTER 会重建表，尽量避开高峰），再删 7 张新表。

-- ---- 1. 删除新增列（api_sources / source_keys / request_logs）----
ALTER TABLE `api_sources`
  DROP KEY `idx_provider`,
  DROP COLUMN `provider_id`,
  DROP COLUMN `weight`,
  DROP COLUMN `connect_timeout_ms`,
  DROP COLUMN `max_conns`,
  DROP COLUMN `status_reason`,
  DROP COLUMN `disabled_at`,
  DROP COLUMN `model_map_capability`;

ALTER TABLE `source_keys`
  DROP KEY `idx_source_account`,
  DROP KEY `idx_expires`,
  DROP COLUMN `account_key`,
  DROP COLUMN `weight`,
  DROP COLUMN `max_concurrency`,
  DROP COLUMN `rpm_limit`,
  DROP COLUMN `tpm_limit`,
  DROP COLUMN `expires_at`,
  DROP COLUMN `status_reason`,
  DROP COLUMN `last_error_at`,
  DROP COLUMN `last_error_code`;

ALTER TABLE `request_logs`
  DROP COLUMN `capability_snapshot_id`,
  DROP COLUMN `upstream_model_version`;

-- ---- 2. 删除阶段 3 新建的 7 张表（数据一并丢弃）----
DROP TABLE IF EXISTS `model_price_versions`;
DROP TABLE IF EXISTS `model_capability_snapshots`;
DROP TABLE IF EXISTS `model_alias_bindings`;
DROP TABLE IF EXISTS `upstream_models`;
DROP TABLE IF EXISTS `model_versions`;
DROP TABLE IF EXISTS `model_definitions`;
DROP TABLE IF EXISTS `providers`;
