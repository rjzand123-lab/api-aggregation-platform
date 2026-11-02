<?php
/**
 * 通用函数入口 —— 聚合加载各子模块
 */
declare(strict_types=1);

require_once __DIR__ . '/http_helpers.php';
require_once __DIR__ . '/request_helpers.php';
require_once __DIR__ . '/multimodal_helpers.php';
require_once __DIR__ . '/csrf_helpers.php';
require_once __DIR__ . '/model_helpers.php';
// 出站 URL 守卫（SSRF 防护）：source_save 的 base_url / balance_url 校验用
require_once __DIR__ . '/url-guard.php';
