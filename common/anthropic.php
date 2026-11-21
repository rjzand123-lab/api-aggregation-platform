<?php
/**
 * Anthropic Messages 协议支持（聚合入口）
 * 双向桥接，中心格式是 OpenAI chat：
 *   客户端 Anthropic → anthropic-request.php → chat → 主干 → anthropic-stream-out/anthropic-response → 客户端
 *   chat 客户端 → chat_request_to_anthropic → Anthropic 上游 → anthropic-response/stream-in → chat → 客户端
 */
declare(strict_types=1);

require_once __DIR__ . '/anthropic-request.php';
require_once __DIR__ . '/anthropic-tools.php';
require_once __DIR__ . '/anthropic-count.php';
require_once __DIR__ . '/anthropic-response.php';
require_once __DIR__ . '/anthropic-error.php';
require_once __DIR__ . '/anthropic-stream-in.php';
require_once __DIR__ . '/anthropic-stream-out.php';
require_once __DIR__ . '/anthropic-upstream.php';
