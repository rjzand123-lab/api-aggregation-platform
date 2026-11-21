<?php
/**
 * 余额系统迁移（幂等）：钱包字段 + 费率表 + 流水表 + 卡密表
 * 由 common/migrate.php 的 migrate_db() 调用；表名/列名全部为代码内固定常量，无外部输入。
 */
declare(strict_types=1);

/** 既有表补齐余额字段 */
function migrate_billing_columns(): void
{
    if (!db_has_column('users', 'balance')) {
        $sql = "ALTER TABLE users ADD COLUMN balance DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '账户余额(元)' AFTER level";
        db()->prepare($sql)->execute();
    }
    if (!db_has_column('users', 'granted_balance')) {
        $sql = "ALTER TABLE users ADD COLUMN granted_balance DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '余额中赠送部分(元)，扣费优先扣它' AFTER balance";
        db()->prepare($sql)->execute();
    }
    if (!db_has_column('users', 'granted_expire_at')) {
        $sql = "ALTER TABLE users ADD COLUMN granted_expire_at DATETIME NULL COMMENT '赠送余额过期时间，NULL=永不过期' AFTER granted_balance";
        db()->prepare($sql)->execute();
    }
    if (!db_has_column('client_keys', 'quota_limit')) {
        $sql = "ALTER TABLE client_keys ADD COLUMN quota_limit DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '本密钥累计消费封顶(元)，0=不限' AFTER daily_limit";
        db()->prepare($sql)->execute();
    }
    if (!db_has_column('client_keys', 'quota_used')) {
        $sql = "ALTER TABLE client_keys ADD COLUMN quota_used DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '本密钥累计已消费(元)' AFTER quota_limit";
        db()->prepare($sql)->execute();
    }
    if (!db_has_column('request_logs', 'cost')) {
        $sql = "ALTER TABLE request_logs ADD COLUMN cost DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '本次消费(元)，0=未计费' AFTER cached_tokens";
        db()->prepare($sql)->execute();
    }
}

/** 费率规则表 */
function migrate_price_rules_table(): void
{
    if (db_has_table('price_rules')) {
        return;
    }
    $sql = "CREATE TABLE IF NOT EXISTS price_rules (
        id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
        source_id INT UNSIGNED NULL COMMENT '所属API源ID，NULL=全站默认',
        model VARCHAR(100) NOT NULL DEFAULT '*' COMMENT '模型名(不含档位前缀)，*=该范围内任意模型',
        input_price DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '输入单价 元/每百万token(不含命中缓存)',
        output_price DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '输出单价 元/每百万token',
        cached_price DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '命中缓存输入单价 元/每百万token',
        enabled TINYINT NOT NULL DEFAULT 1 COMMENT '0=停用 1=启用',
        remark VARCHAR(100) NOT NULL DEFAULT '',
        created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
        updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
        INDEX idx_source_model (source_id, model)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='计费费率规则'";
    db()->prepare($sql)->execute();
}

/** 余额流水表 */
function migrate_balance_logs_table(): void
{
    if (db_has_table('balance_logs')) {
        return;
    }
    $sql = "CREATE TABLE IF NOT EXISTS balance_logs (
        id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
        user_id INT UNSIGNED NOT NULL COMMENT '所属用户ID',
        client_key_id INT UNSIGNED NULL COMMENT '触发消费的密钥ID',
        type VARCHAR(16) NOT NULL COMMENT 'recharge=充值 grant=赠送 consume=消费 redeem=卡密兑换 adjust=后台调整',
        amount DECIMAL(12,6) NOT NULL COMMENT '变动金额(元)，入账为正、扣减为负',
        balance_after DECIMAL(12,6) NOT NULL COMMENT '变动后总余额(元)',
        grant_part DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '入账=本次计入赠送的部分；扣减=本次扣掉的赠送额',
        model VARCHAR(100) NOT NULL DEFAULT '',
        source_id INT UNSIGNED NULL,
        prompt_tokens INT NOT NULL DEFAULT 0,
        completion_tokens INT NOT NULL DEFAULT 0,
        cached_tokens INT NOT NULL DEFAULT 0,
        request_log_id BIGINT UNSIGNED NULL COMMENT '关联的 request_logs.id',
        remark VARCHAR(200) NOT NULL DEFAULT '',
        operator VARCHAR(50) NOT NULL DEFAULT '' COMMENT '操作者：管理员名/system/redeem',
        created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
        INDEX idx_user_created (user_id, created_at),
        INDEX idx_type (type)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='余额流水'";
    db()->prepare($sql)->execute();
}

/** 充值卡密表 */
function migrate_redeem_codes_table(): void
{
    if (db_has_table('redeem_codes')) {
        return;
    }
    $sql = "CREATE TABLE IF NOT EXISTS redeem_codes (
        id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
        code VARCHAR(32) NOT NULL COMMENT '卡密明文（需可反复查看分发，故不哈希）',
        amount DECIMAL(10,2) NOT NULL COMMENT '面额(元)',
        kind TINYINT NOT NULL DEFAULT 0 COMMENT '0=计入充值 1=计入赠送',
        batch_no VARCHAR(32) NOT NULL DEFAULT '' COMMENT '生成批次号',
        status TINYINT NOT NULL DEFAULT 0 COMMENT '0=未用 1=已用 2=作废',
        created_by VARCHAR(50) NOT NULL DEFAULT '' COMMENT '生成者',
        used_by INT UNSIGNED NULL COMMENT '兑换用户ID',
        used_at DATETIME NULL,
        used_ip VARCHAR(45) NOT NULL DEFAULT '',
        created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
        UNIQUE KEY uk_code (code),
        INDEX idx_status_batch (status, batch_no)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='充值卡密'";
    db()->prepare($sql)->execute();
}

/** 执行余额系统迁移（重复调用安全） */
function migrate_billing(): void
{
    migrate_billing_columns();
    migrate_price_rules_table();
    migrate_balance_logs_table();
    migrate_redeem_codes_table();
}
