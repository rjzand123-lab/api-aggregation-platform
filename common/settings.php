<?php
/**
 * 全局配置项读写（settings 表 key-value）
 * 与 common/proxy-config.php 中硬编码 'proxy' 键的读写互不复用：本文件只服务零散开关项。
 */
declare(strict_types=1);

/** 读取配置项；键不存在或库未就绪时返回 $def */
function setting_get(string $key, string $def = ''): string
{
    if (!db_has_table('settings')) {
        return $def; // 安装流程早期表可能还不存在
    }
    $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ? LIMIT 1');
    $stmt->execute([$key]);
    $v = $stmt->fetchColumn();
    return ($v === false || $v === null) ? $def : (string)$v;
}

/** 写入配置项（UPSERT） */
function setting_put(string $key, string $value): void
{
    db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE svalue = VALUES(svalue)')
       ->execute([$key, $value]);
}
