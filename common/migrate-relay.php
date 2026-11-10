<?php
/**
 * 反代账号状态表迁移（签到计划 + 积分缓存）
 *
 * 为什么单独一张表：反代账号的「每天随机时间签到」「剩余积分」都是后台展示用的
 * 状态，属于运营数据，不能塞进 settings（会撑爆 key-value）或 api_sources（按源存，
 * 而积分是按账号存的）。一行 = 一个（源, 账号）组合。
 *
 * 账号标识用凭据里的稳定 ID（Trae userId / WorkBuddy uid），不用 source_keys.id——
 * 源每次保存都会 DELETE+INSERT 重建密钥行，key id 不稳定。
 *
 * 关联：common/relay-state.php（读写）、common/relay-cron.php（定时任务）、
 *       common/migrate.php（步骤注册）。
 */
declare(strict_types=1);

/** 建表（幂等）；由 migrate_db() 在版本升级时调用 */
function migrate_relay_state(): void
{
    if (db_has_table('relay_account_state')) {
        return;
    }
    db()->exec("CREATE TABLE IF NOT EXISTS relay_account_state (
        id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
        source_id INT UNSIGNED NOT NULL COMMENT 'api_sources.id',
        account_key VARCHAR(64) NOT NULL DEFAULT '' COMMENT '账号稳定标识（userId/uid）',
        protocol VARCHAR(32) NOT NULL DEFAULT '' COMMENT '反代协议 id',
        checkin_enabled TINYINT NOT NULL DEFAULT 0 COMMENT '1=开启每日自动签到',
        checkin_start CHAR(5) NOT NULL DEFAULT '00:00' COMMENT '随机窗口开始 HH:MM',
        checkin_end CHAR(5) NOT NULL DEFAULT '23:59' COMMENT '随机窗口结束 HH:MM',
        next_checkin_at INT UNSIGNED NULL COMMENT '下次签到时间戳（窗口内随机）',
        last_checkin_date DATE NULL COMMENT '最近一次有效签到日期（防同日重复）',
        last_checkin_at INT UNSIGNED NULL,
        last_checkin_state VARCHAR(16) NOT NULL DEFAULT '' COMMENT 'claimed/already/unsupported/failed/disabled',
        last_checkin_msg VARCHAR(255) NOT NULL DEFAULT '',
        credits_remain DECIMAL(12,2) NULL COMMENT '剩余积分（NULL=未知）',
        credits_total DECIMAL(12,2) NULL,
        credits_consumed DECIMAL(12,2) NULL,
        credits_ratio DECIMAL(8,3) NULL,
        credits_at INT UNSIGNED NULL COMMENT '积分缓存时间戳',
        credits_error VARCHAR(255) NOT NULL DEFAULT '',
        updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
        UNIQUE KEY uk_source_account (source_id, account_key),
        KEY idx_due (checkin_enabled, next_checkin_at),
        KEY idx_credits (credits_at)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='反代账号签到计划与积分缓存'");
}
