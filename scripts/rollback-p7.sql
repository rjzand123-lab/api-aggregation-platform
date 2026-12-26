-- 阶段 7（用户权限、安全与风控）回滚参考脚本
-- 说明：阶段 7 迁移只做新增（5 张新表 + admins.role_id + client_keys 6 列 + settings 开关），
-- 无破坏性 DDL。回滚优先走开关与配置，不删表、不删审计记录。
-- 与 internal/config/registry.go 的 risk_* 键、rbac_seed.go 内置角色保持一致。

-- 1) 备份提示（人工执行）
-- mysqldump -u<user> -p <db> admin_roles admin_role_permissions risk_events \
--   admin_audit_logs used_nonces admins client_keys settings > backup_p7_tables.sql

-- 2) 关闭风控自动动作（默认即关；显式置 0 防止曾被打开）
INSERT INTO `settings` (`skey`, `svalue`) VALUES ('risk_auto_disable_key', '0')
  ON DUPLICATE KEY UPDATE `svalue` = '0';
-- 如需整体停用风控事件采集：置 risk_events_enabled = 0
-- INSERT INTO `settings` (`skey`, `svalue`) VALUES ('risk_events_enabled', '0')
--   ON DUPLICATE KEY UPDATE `svalue` = '0';

-- 3) 关闭风控阈值规则（0 = 关闭该规则；恢复默认值用下方注释）
-- UPDATE `settings` SET `svalue` = '0' WHERE `skey` IN (
--   'risk_keyleak_distinct_ips', 'risk_keyleak_distinct_uas', 'risk_keyleak_burst_new_ips',
--   'risk_anomaly_rate_multiplier', 'risk_anomaly_daily_multiplier', 'risk_anomaly_unit_price_multiplier');

-- 4) 可选：清空 Key 访问控制字段，恢复「旧 Key 不限」行为（只影响曾配置过的 Key）
-- UPDATE `client_keys` SET `ip_whitelist` = '', `ip_blacklist` = '', `allowed_models` = '',
--   `allowed_sources` = '', `max_concurrent` = 0, `tpm_limit` = 0
-- WHERE `ip_whitelist` <> '' OR `ip_blacklist` <> '' OR `allowed_models` <> ''
--   OR `allowed_sources` <> '' OR `max_concurrent` <> 0 OR `tpm_limit` <> 0;

-- 5) 可选：把管理员角色恢复为「存量超管」语义（role_id = NULL 即超管，兼容存量）
-- UPDATE `admins` SET `role_id` = NULL;

-- 注意：
--   - 不要 DROP admin_roles / admin_role_permissions / risk_events / admin_audit_logs / used_nonces：
--     admin_audit_logs 与 risk_events 是只增不删的审计/风控记录（p7 §3.3）。
--   - 不要把 RBAC 权限校验整体关闭：无权限管理员会被 403；如需放宽，给对应管理员分配
--     super_admin 角色或 role_id = NULL，而不是删表。
--   - 结构回滚（删列/删表）前必须确认无代码引用；本阶段不承诺结构回滚。
