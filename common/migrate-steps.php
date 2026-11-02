<?php
/**
 * 数据库迁移步骤 1-8（表结构/等级/密钥加固/多上游密钥）
 * 由 common/migrate.php 的 migrate_db() 调度调用；幂等，可重复执行。
 * 所有表名/列名均为代码内固定常量，参数化调用，无外部输入。
 */
declare(strict_types=1);

/** 步骤1-5：用户/密钥/源/日志基础表与列（幂等 DDL） */
function migrate_tables(): void
{
    // 1. users 表（固定 DDL 语句）
    if (!db_has_table('users')) {
        $sql = 'CREATE TABLE IF NOT EXISTS users (id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY, username VARCHAR(50) NOT NULL, pass_hash VARCHAR(255) NOT NULL, level TINYINT NOT NULL DEFAULT 0, allow_paid TINYINT NOT NULL DEFAULT 0, enabled TINYINT NOT NULL DEFAULT 1, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE KEY uk_username (username)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci';
        db()->prepare($sql)->execute();
    }
    // 2. client_keys.user_id（用户系统升级）
    if (!db_has_column('client_keys', 'user_id')) {
        db()->prepare('ALTER TABLE client_keys ADD COLUMN user_id INT UNSIGNED NULL AFTER id')->execute();
        db()->prepare('ALTER TABLE client_keys ADD INDEX idx_user (user_id)')->execute();
    }
    // 3. api_sources.tier 注释含义升级为三档（0/1/2），列已存在则无需改结构
    if (!db_has_column('api_sources', 'tier')) {
        db()->prepare('ALTER TABLE api_sources ADD COLUMN tier TINYINT NOT NULL DEFAULT 0 AFTER balance_url')->execute();
    }
    // 4. client_keys.key_type（三级密钥类型，NULL=超级密钥全权限）
    if (!db_has_column('client_keys', 'key_type')) {
        db()->prepare('ALTER TABLE client_keys ADD COLUMN key_type TINYINT NULL AFTER key_value')->execute();
    }
    // 4b. api_sources.user_id（用户自接源：NULL=全局源，非空=该用户的自有源，路由时自有源优先）
    if (!db_has_column('api_sources', 'user_id')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN user_id INT UNSIGNED NULL COMMENT '所属用户ID，NULL=后台全局源' AFTER id")->execute();
        db()->prepare('ALTER TABLE api_sources ADD INDEX idx_user (user_id)')->execute();
    }
    // 5. request_logs token 统计列（含缓存命中）—— 列名均为代码内固定常量
    if (!db_has_column('request_logs', 'prompt_tokens')) {
        db()->prepare('ALTER TABLE request_logs ADD COLUMN prompt_tokens INT NOT NULL DEFAULT 0 AFTER error_message')->execute();
    }
    if (!db_has_column('request_logs', 'completion_tokens')) {
        db()->prepare('ALTER TABLE request_logs ADD COLUMN completion_tokens INT NOT NULL DEFAULT 0 AFTER error_message')->execute();
    }
    if (!db_has_column('request_logs', 'cached_tokens')) {
        db()->prepare('ALTER TABLE request_logs ADD COLUMN cached_tokens INT NOT NULL DEFAULT 0 AFTER error_message')->execute();
    }
    // 6. admins 表（管理员凭据迁库；认证唯一来源）
    if (!db_has_table('admins')) {
        db()->prepare('CREATE TABLE IF NOT EXISTS admins (id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY, username VARCHAR(50) NOT NULL, pass_hash VARCHAR(255) NOT NULL, enabled TINYINT NOT NULL DEFAULT 1, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE KEY uk_username (username)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT=\'管理员\'')->execute();
    }
    // 从 config.php 导入现有管理员（仅当表空时执行一次；导入的旧 bcrypt 哈希由懒迁移升级）
    $cnt = (int)db()->query('SELECT COUNT(*) FROM admins')->fetchColumn();
    if ($cnt === 0) {
        $c = $GLOBALS['config']['admin'] ?? ['user' => '', 'pass_hash' => ''];
        if ($c['user'] !== '' && $c['pass_hash'] !== '') {
            db()->prepare('INSERT INTO admins (username, pass_hash, enabled) VALUES (?, ?, 1)')
               ->execute([$c['user'], $c['pass_hash']]);
        }
    }
}

/** 步骤6：用户等级迁移：两级(0/1)+付费开关 → 三级(0/1/2)（幂等，按条件更新） */
function migrate_levels(): void
{
    // 原 level=1 & allow_paid=1 → 2（最高，可建全部密钥）
    // 原 level=1 & allow_paid=0 → 1（中等）
    // 原 level=0              → 0（普通）
    db()->prepare('UPDATE users SET level = 2 WHERE allow_paid = 1 AND level = 1')->execute();
    db()->prepare('UPDATE users SET level = 2 WHERE allow_paid = 1 AND level = 0')->execute();
}

/** 步骤7：密钥存储加固迁移（一次性、幂等） */
function migrate_key_security(): void
{
    // 7a. client_keys.key_value 扩列：SHA-256 哈希（h: + 64hex = 67 字符）超过原 VARCHAR(64)
    if (db_has_column('client_keys', 'key_value')) {
        db()->exec('ALTER TABLE client_keys MODIFY key_value VARCHAR(100) NOT NULL COMMENT \'密钥(SHA-256哈希)\'');
    }
    // 7b. api_sources.api_key 明文 → AES-256-GCM 密文（仅老库有此列；新装库已无该列）
    if (db_has_column('api_sources', 'api_key')) {
        foreach (db()->query("SELECT id, api_key FROM api_sources WHERE api_key <> ''") as $row) {
            $plain = (string)$row['api_key'];
            if (strncmp($plain, 'v2:', 3) === 0) {
                continue; // 已是密文
            }
            db()->prepare('UPDATE api_sources SET api_key = ? WHERE id = ?')->execute([key_encrypt($plain), (int)$row['id']]);
        }
    }
    // 7c. client_keys.key_value 明文 → SHA-256 哈希（h: 前缀，已哈希的跳过）
    foreach (db()->query("SELECT id, key_value FROM client_keys WHERE key_value <> ''") as $row) {
        $v = (string)$row['key_value'];
        if (strncmp($v, 'h:', 2) === 0) {
            continue; // 已是哈希
        }
        db()->prepare('UPDATE client_keys SET key_value = ? WHERE id = ?')->execute([key_hash($v), (int)$row['id']]);
    }
}

/** 步骤8：多上游密钥 source_keys 表 + request_logs.source_key_id + 老库 api_key 迁入（幂等） */
function migrate_source_keys(): void
{
    if (!db_has_table('source_keys')) {
        $sql = "CREATE TABLE IF NOT EXISTS source_keys (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            source_id INT UNSIGNED NOT NULL,
            note VARCHAR(100) NOT NULL DEFAULT '',
            key_value VARCHAR(500) NOT NULL DEFAULT '',
            enabled TINYINT NOT NULL DEFAULT 1,
            request_count INT NOT NULL DEFAULT 0,
            success_count INT NOT NULL DEFAULT 0,
            fail_count INT NOT NULL DEFAULT 0,
            last_used DATETIME NULL,
            created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
            INDEX idx_source (source_id)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci";
        db()->prepare($sql)->execute();
    }
    if (!db_has_column('request_logs', 'source_key_id')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN source_key_id INT UNSIGNED NULL COMMENT '实际使用的上游密钥ID' AFTER source_id")->execute();
    }
    // 老库每个有 api_key 的源迁入 source_keys 首行（密文直接搬，enabled=1；已迁入的跳过）
    if (db_has_column('api_sources', 'api_key') && db_has_table('source_keys')) {
        foreach (db()->query("SELECT id, api_key FROM api_sources WHERE api_key <> ''") as $row) {
            $sid = (int)$row['id'];
            $has = db()->prepare('SELECT COUNT(*) FROM source_keys WHERE source_id = ?');
            $has->execute([$sid]);
            if ((int)$has->fetchColumn() > 0) {
                continue; // 已迁入
            }
            db()->prepare('INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?, ?, ?, 1)')
                ->execute([$sid, '原密钥', (string)$row['api_key']]);
        }
    }
}