<?php
/**
 * mihomo（Clash Meta 内核）本地代理管理（入口文件）
 * 拆分：proxy-mihomo-api.php 核心 API · proxy-mihomo-ops.php 节点操作
 * mihomo 由 cron 保活（proxy/keepalive.sh），PHP 只通过本地 API 读取/切换节点。
 * 被 common/proxy.php require。
 */
declare(strict_types=1);

require_once __DIR__ . '/proxy-mihomo-api.php';
require_once __DIR__ . '/proxy-mihomo-ops.php';
