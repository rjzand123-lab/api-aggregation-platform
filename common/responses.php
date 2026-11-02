<?php
/**
 * OpenAI Responses 协议转换 - 入口文件
 * 客户端 POST /v1/responses → 上游 chat/completions → 客户端 responses 格式
 * 流式：上游 chat SSE → 重组为 responses 事件流（response.created / output_text.delta / done …）
 *
 * 本文件为入口，实际功能拆分至：
 *   - responses-request.php  : 请求体转换（responses → chat/completions）
 *   - responses-convert.php  : 非流式响应转换、响应对象构造、SSE 输出工具
 *   - responses-stream.php   : 流式 SSE 转换器
 */
declare(strict_types=1);

require_once __DIR__ . '/responses-request.php';
require_once __DIR__ . '/responses-convert.php';
require_once __DIR__ . '/responses-stream.php';
