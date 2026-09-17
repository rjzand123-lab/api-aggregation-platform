<?php
/**
 * 数据库自动迁移（幂等，老库升级用）
 * 探测缺表/缺列则自动补齐，可重复执行、无副作用。
 * 在 admin_begin() 与 v1/index.php 开头调用。
 * 所有表名/列名均为代码内固定常量，参数化调用，无外部输入。
 * 步骤按主题拆分：步骤1-8 在 migrate-steps.php，余额系统在 migrate-billing.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/migrate-steps.php';
require_once __DIR__ . '/migrate-billing.php';
// db_has_column / db_has_table 的真实实现位于 source-cache.php（本文件兜底包装引用的
// \common\router\ 命名空间已不存在）：先加载真实定义，避免包装触发时调用未定义函数
require_once __DIR__ . '/source-cache.php';

// db_has_column 和 db_has_table 已移至 common/router.php 避免重复声明

/** @see \common\router\db_has_column() */
if (!function_exists('db_has_column')) {
    function db_has_column(string $table, string $column): bool
    {
        return \common\router\db_has_column($table, $column);
    }
}

/** @see \common\router\db_has_table() */
if (!function_exists('db_has_table')) {
    function db_has_table(string $table): bool
    {
        return \common\router\db_has_table($table);
    }
}

/** 迁移版本号：新增迁移步骤时 +1，同时确保旧版本标记文件失效（重新执行迁移后自动覆盖） */
define('DB_MIGRATION_VERSION', '23');

/** 执行迁移（重复调用安全）；首次完成后写入版本标记，后续请求直接跳过全部检测 */
function migrate_db(): void
{
    // 版本化标记文件存在且版本一致 → 全部迁移已完成，跳过 information_schema/DDL 检测
    // （这些检测在 v1 接口每次请求都会触发，实测约 50-80ms/请求）
    $flagFile = dirname(__DIR__) . '/install/.migrated';
    if (is_file($flagFile) && trim((string)@file_get_contents($flagFile)) === DB_MIGRATION_VERSION) {
        return;
    }
    migrate_tables();
    migrate_levels();
    migrate_key_security();
    migrate_source_keys();
    migrate_columns();
    migrate_misc();
    migrate_billing();
    // 全部迁移检查通过 → 写入版本标记，后续请求跳过检测
    @file_put_contents($flagFile, DB_MIGRATION_VERSION);
}

/** 步骤9-15：单列新增（vision_models / consecutive_fail / source_key_note / request_body / upstream_error / ds_opt / use_proxy） */
function migrate_columns(): void
{
    // 9. 多模态模型标记：api_sources.vision_models（JSON数组）
    if (!db_has_column('api_sources', 'vision_models')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN vision_models TEXT NULL COMMENT '多模态(图片)模型列表，JSON数组' AFTER models")->execute();
    }
    // 10. source_keys.consecutive_fail（连续失败计数器，用于智能跳过失效 Key）
    if (!db_has_column('source_keys', 'consecutive_fail')) {
        db()->prepare("ALTER TABLE source_keys ADD COLUMN consecutive_fail INT NOT NULL DEFAULT 0 COMMENT '连续失败次数，成功一次清零' AFTER fail_count")->execute();
    }
    // 11. request_logs.source_key_note（实际使用的上游密钥备注名快照）
    if (!db_has_column('request_logs', 'source_key_note')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN source_key_note VARCHAR(100) NOT NULL DEFAULT '' COMMENT '实际使用的上游密钥备注' AFTER source_key_id")->execute();
    }
    // 12. request_logs.request_body（完整请求 JSON，调试用）
    if (!db_has_column('request_logs', 'request_body')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN request_body MEDIUMTEXT NULL COMMENT '请求体完整JSON（调试用）' AFTER cached_tokens")->execute();
    }
    // 13. request_logs.upstream_error（上游返回的原始错误体，调试 4xx/5xx 用）
    if (!db_has_column('request_logs', 'upstream_error')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN upstream_error MEDIUMTEXT NULL COMMENT '上游返回的原始错误体(JSON/文本)' AFTER request_body")->execute();
    }
    // 14. client_keys.ds_opt（密钥级 DeepSeek 优化开关）
    if (!db_has_column('client_keys', 'ds_opt')) {
        db()->prepare("ALTER TABLE client_keys ADD COLUMN ds_opt TINYINT NOT NULL DEFAULT 0 COMMENT 'DeepSeek优化开关:0=关 1=开' AFTER key_type")->execute();
    }
    // 15. api_sources.use_proxy（源级代理开关）
    if (!db_has_column('api_sources', 'use_proxy')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN use_proxy TINYINT NOT NULL DEFAULT 0 COMMENT '走代理开关:0=直连 1=经代理转发' AFTER extra_headers")->execute();
    }
    // 23. client_keys.rep_detect（密钥级复读熔断开关：检测到模型复读死循环时强制截断输出）
    if (!db_has_column('client_keys', 'rep_detect')) {
        db()->prepare("ALTER TABLE client_keys ADD COLUMN rep_detect TINYINT NOT NULL DEFAULT 0 COMMENT '复读熔断开关:0=关 1=开（检测到模型复读死循环时强制截断输出）' AFTER ds_opt")->execute();
    }
}

/** 步骤16-19：settings 表 / protocol 列 / 赠送余额过期时间 */
function migrate_misc(): void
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