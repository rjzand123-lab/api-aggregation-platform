<?php
/**
 * 路由：为请求选择上游 API 源（模块入口）
 * 规则：启用 → 优先级升序 → 支持该模型 → 未触发分钟限流
 */
declare(strict_types=1);

require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/source-perms.php';
require_once __DIR__ . '/source-keys.php';
require_once __DIR__ . '/source-models.php';
require_once __DIR__ . '/model-tiers.php';
require_once __DIR__ . '/source-ratelimit.php';
require_once __DIR__ . '/source-selector.php';
require_once __DIR__ . '/source-helpers.php';

// 所有函数已通过上述文件提供，此文件仅作为模块入口保持向后兼容
