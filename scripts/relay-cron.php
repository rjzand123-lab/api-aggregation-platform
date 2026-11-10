<?php
/**
 * 反代账号定时任务入口（cron 用，每分钟一次）
 *
 * 用法：crontab -u www
 *   * * * * * /www/server/php/83/bin/php /www/wwwroot/<站点>/scripts/relay-cron.php >> /www/wwwroot/<站点>/runtime/relay-cron.log 2>&1
 *
 * 职责：加文件锁防止上一轮未结束时重入，然后执行 common/relay-cron.php 的
 * 「刷新积分缓存 + 到点自动签到」，输出一行统计供日志排查。
 *
 * 关联：common/relay-cron.php、common/relay-state.php、common/relay-account-ops.php。
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}

require_once __DIR__ . '/../common/bootstrap.php';
require_once __DIR__ . '/../common/relay-cron.php';

$lockFile = dirname(__DIR__) . '/runtime/relay-cron.lock';
$lock = @fopen($lockFile, 'c');
if ($lock === false) {
    fwrite(STDERR, "无法创建锁文件 {$lockFile}\n");
    exit(1);
}
// 非阻塞加锁：上一轮还在跑（网络慢）时本轮直接跳过，不排队堆积
if (!flock($lock, LOCK_EX | LOCK_NB)) {
    exit(0);
}

$summary = relay_cron_run();
echo date('Y-m-d H:i:s') . ' relay-cron: ' . json_encode($summary, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL;

flock($lock, LOCK_UN);
fclose($lock);
