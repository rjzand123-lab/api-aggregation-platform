<?php
/**
 * 载荷文件保留期清理（独立于存储读写，供后台清理与 cron 共用）
 *
 * 关联：
 *   - common/payload-store.php  提供 payload_abs / payload_root（本文件只做目录级删除）
 *   - api/admin-routes/logs.php  「清理日志」时同步删载荷文件（避免孤儿文件）
 *   - scripts/payload-cleanup.php cron 保留期清理
 */
declare(strict_types=1);

require_once __DIR__ . '/payload-store.php';

/** 删除单个日期目录下所有文件并移除空目录；返回删除文件数 */
function payload_purge_day(string $dayDir): int
{
    $abs = payload_abs($dayDir . '/x');
    if ($abs === null) {
        return 0;
    }
    $dir = dirname($abs);
    if (!is_dir($dir)) {
        return 0;
    }
    $n = 0;
    foreach ((array)@scandir($dir) as $f) {
        if ($f === '.' || $f === '..') {
            continue;
        }
        if (@unlink($dir . '/' . $f)) {
            $n++;
        }
    }
    @rmdir($dir);
    return $n;
}

/** 删除 $dateYmd（含）之前所有日期目录；返回删除文件数 */
function payload_purge_before(string $dateYmd): int
{
    $root = payload_root();
    if (!is_dir($root)) {
        return 0;
    }
    $n = 0;
    foreach ((array)@scandir($root) as $d) {
        if (!preg_match('/^\d{4}-\d{2}-\d{2}$/', (string)$d)) {
            continue;
        }
        if (strcmp((string)$d, $dateYmd) >= 0) {
            continue;
        }
        $n += payload_purge_day((string)$d);
    }
    return $n;
}

/** 清空全部载荷文件；返回删除文件数 */
function payload_purge_all(): int
{
    $root = payload_root();
    if (!is_dir($root)) {
        return 0;
    }
    $n = 0;
    foreach ((array)@scandir($root) as $d) {
        if (!preg_match('/^\d{4}-\d{2}-\d{2}$/', (string)$d)) {
            continue;
        }
        $n += payload_purge_day((string)$d);
    }
    return $n;
}
