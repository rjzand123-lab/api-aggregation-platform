<?php
/**
 * 数据库迁移步骤 16-22：settings / 协议列 / 注册审计 / 累计 Token / 每日签到
 * 由 common/migrate.php 的 migrate_misc() 调度；幂等，可重复执行。
 */
declare(strict_types=1);

/** 步骤16-22：全局配置 / 源协议 / 赠送余额过期 / 注册审计 / 累计 Token / 签到表 */
function migrate_settings(): void
{
    // 16. settings 表（key-value 配置存储）
    if (!db_has_table('settings')) {
        $sql = "CREATE TABLE IF NOT EXISTS settings (
            skey VARCHAR(64) NOT NULL PRIMARY KEY,
            svalue TEXT NULL,
            updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='全局配置(key-value)'";
        db()->prepare($sql)->execute();
    }
    // 17. api_sources.protocol（上游协议：openai=chat/completions；anthropic=Messages）
    if (!db_has_column('api_sources', 'protocol')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN protocol VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT '上游协议:openai/anthropic' AFTER base_url")->execute();
    }
    // 19. 赠送余额有效期字段（如果尚未添加）
    if (!db_has_column('users', 'granted_expire_at')) {
        db()->prepare("ALTER TABLE users ADD COLUMN granted_expire_at DATETIME NULL COMMENT '赠送余额过期时间，NULL=永不过期' AFTER granted_balance")->execute();
    }
    // 20. user_registrations 表（前台注册审计：谁在何时以何 IP 注册）
    if (!db_has_table('user_registrations')) {
        $sql = "CREATE TABLE IF NOT EXISTS user_registrations (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            user_id INT UNSIGNED NULL COMMENT 'users.id',
            username VARCHAR(50) NOT NULL COMMENT '注册用户名',
            ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '注册来源IP',
            created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
            INDEX idx_created (created_at)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='前台注册审计'";
        db()->prepare($sql)->execute();
    }
    // 21. usage_totals 表（全站累计 token，独立于请求日志：清空日志不影响累计；BIGINT 无上限）
    if (!db_has_table('usage_totals')) {
        $sql = "CREATE TABLE IF NOT EXISTS usage_totals (
            id TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '固定单行',
            total_tokens BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '历史累计token（成功请求 输入+输出+缓存命中）',
            updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
            PRIMARY KEY (id)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='全站累计token（清空日志不影响）'";
        db()->prepare($sql)->execute();
    }
    // 回填初始值：取余额流水(type=consume)的历史 token 累计。
    // request_logs 可能被清空过（历史 token 已丢失），balance_logs 是计费流水、不受日志清空影响，作为完整历史起点。
    $cnt = (int)db()->query('SELECT COUNT(*) FROM usage_totals')->fetchColumn();
    if ($cnt === 0) {
        $hist = (int)db()->query(
            "SELECT COALESCE(SUM(prompt_tokens),0) + COALESCE(SUM(completion_tokens),0) + COALESCE(SUM(cached_tokens),0)
             FROM balance_logs WHERE type = 'consume'"
        )->fetchColumn();
        db()->prepare('INSERT INTO usage_totals (id, total_tokens) VALUES (1, ?)')->execute([$hist]);
    }
    // 22. user_checkins 表（每日签到：user_id+check_date 唯一约束，天然防并发重复签到）
    if (!db_has_table('user_checkins')) {
        $sql = "CREATE TABLE IF NOT EXISTS user_checkins (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            user_id INT UNSIGNED NOT NULL COMMENT 'users.id',
            check_date DATE NOT NULL COMMENT '签到日（本地时区）',
            amount DECIMAL(10,6) NOT NULL DEFAULT 0 COMMENT '签到入账金额(元)',
            created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
            UNIQUE KEY uk_user_date (user_id, check_date)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='每日签到记录'";
        db()->prepare($sql)->execute();
    }
}
