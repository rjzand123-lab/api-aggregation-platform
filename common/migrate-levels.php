<?php
/**
 * 迁移步骤 37：密钥多档位（client_keys.key_tiers 掩码）+ 五级用户等级语义。
 *
 * 背景：密钥类型从「单选一个档位」改为「复选多个公共档位」，一个密钥可同时授权免费+中等。
 * 旧库用 key_type（0-5/NULL）表达单档位，这里一次性换算成掩码；换算只在新列刚创建时执行，
 * 避免每次迁移把用户后来手动改过的多选结果覆盖掉。
 */
declare(strict_types=1);

/** 步骤37：新增 key_tiers 列并回填旧 key_type */
function migrate_key_tiers(): void
{
    if (db_has_column('client_keys', 'key_tiers')) {
        return; // 已迁移过：保留用户后来的多选结果
    }
    db()->prepare(
        "ALTER TABLE client_keys ADD COLUMN key_tiers TINYINT UNSIGNED NOT NULL DEFAULT 1 "
        . "COMMENT '可调用档位掩码：免费1 中等2 高级4 付费8' AFTER key_type"
    )->execute();
    // 旧单档位 → 掩码：0=免费 1=中等 2=高级 3=免费+中等+高级 4=付费 5=全权限 NULL=超级密钥 6=反代
    db()->prepare(
        'UPDATE client_keys SET key_tiers = CASE
            WHEN key_type IS NULL THEN 15
            WHEN key_type = 0 THEN 1
            WHEN key_type = 1 THEN 2
            WHEN key_type = 2 THEN 4
            WHEN key_type = 3 THEN 7
            WHEN key_type = 4 THEN 8
            WHEN key_type = 5 THEN 15
            WHEN key_type = 6 THEN 0
            ELSE 1 END'
    )->execute();
}
