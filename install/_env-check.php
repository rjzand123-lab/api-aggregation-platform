<?php
/**
 * 安装向导 - 环境检查
 * 被 install/index.php require。
 * 设置变量：$env (检查项数组), $envAllOk (是否全部通过)
 * 需要的变量（由 index.php 提供）：无特殊依赖
 */
declare(strict_types=1);

$env = [];
$env['php'] = ['label' => 'PHP 版本 ≥ 8.1', 'ok' => version_compare(PHP_VERSION, '8.1.0', '>='), 'detail' => PHP_VERSION];
foreach (['pdo_mysql', 'curl', 'mbstring', 'json', 'redis', 'apcu'] as $ext) {
    $env[$ext] = ['label' => 'PHP 扩展 ' . $ext, 'ok' => extension_loaded($ext), 'detail' => extension_loaded($ext) ? '已加载' : '未加载（请联系主机商开启）'];
}
$env['schema'] = ['label' => '数据库结构文件 schema.sql', 'ok' => is_file(__DIR__ . '/schema.sql'), 'detail' => is_file(__DIR__ . '/schema.sql') ? '存在' : '缺失'];
$env['w_install'] = ['label' => 'install/ 目录可写（生成安装锁）', 'ok' => is_writable(__DIR__), 'detail' => is_writable(__DIR__) ? '可写' : '不可写'];
$env['w_config'] = ['label' => 'common/ 目录可写（生成配置）', 'ok' => is_writable(dirname(__DIR__) . '/common'), 'detail' => is_writable(dirname(__DIR__) . '/common') ? '可写' : '不可写'];
$envAllOk = true;
foreach ($env as $e) { if (!$e['ok']) { $envAllOk = false; break; } }
