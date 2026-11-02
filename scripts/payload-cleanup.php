<?php
/**
 * 载荷文件保留期清理（cron 用）
 *
 * 用法：php scripts/payload-cleanup.php [保留天数=30]
 * 功能：删除 runtime/logs/payload/ 下超过保留天数的日期目录（按目录名日期判断）。
 *      仅清载荷文件，不动 request_logs 表（后台「清理日志」按钮管理库内行）。
 * 关联：common/payload-purge.php（payload_purge_before）。
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    fwrite(STDERR, "仅支持命令行运行\n");
    exit(1);
}

require_once __DIR__ . '/../common/payload-purge.php';

$keep = isset($argv[1]) ? (int)$argv[1] : 30;
if ($keep < 1 || $keep > 3650) {
    fwrite(STDERR, "保留天数需在 1~3650 之间\n");
    exit(1);
}

$cutoff = date('Y-m-d', strtotime("-{$keep} days"));
$n = payload_purge_before($cutoff);
echo date('Y-m-d H:i:s') . " payload-cleanup: 删除 {$cutoff} 之前的载荷文件 {$n} 个\n";
