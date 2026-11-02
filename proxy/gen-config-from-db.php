<?php
/**
 * 从 sub_url.txt 读取订阅链接列表并输出（cron 更新订阅用）
 * 用法: php proxy/gen-config-from-db.php
 * 输出: 每行一个订阅链接（供 keepalive.sh 使用）
 */
declare(strict_types=1);

$file = __DIR__ . '/sub_url.txt';
if (is_file($file)) {
    $content = trim((string)@file_get_contents($file));
    if ($content !== '') {
        echo $content;
    }
}
