<?php
/**
 * OpenAI 兼容 API 入口（前端控制器）
 * 访问路径：/v1/chat/completions  /v1/responses  /v1/messages  /v1/models
 */
declare(strict_types=1);

// 请求到达时间：PHP-FPM 收到本次请求的 Unix 时间戳（微秒精度）。
// 用于日志三时间点的第一点 recv_at，必须在任何业务逻辑（路由/鉴权/读体/限流）之前取，
// 否则会把前段开销算丢。REQUEST_TIME_FLOAT 由 FPM 在收到请求时写入。
$recvTs = isset($_SERVER['REQUEST_TIME_FLOAT']) ? (float)$_SERVER['REQUEST_TIME_FLOAT'] : microtime(true);

try {
    // 路由解析、CORS、认证
    [$route, $client, $keyType, $userId, $isAnthropic] = require __DIR__ . '/routes.php';
} catch (Throwable $e) {
    // 不向客户端泄露内部错误细节，仅记录到 PHP 错误日志
    error_log('[v1 routes] ' . $e->getMessage() . ' in ' . $e->getFile() . ':' . $e->getLine());
    client_api_error('服务器内部错误', 500, 'internal_server_error');
}

// ---------- 模型列表接口 ----------
if ($route === '/models') {
    require_once __DIR__ . '/models.php';
    $prefer = isset($client['prefer']) && (string)$client['prefer'] === 'coding' ? 'coding' : 'chat';
    handle_models_route($keyType, $userId, $prefer);
}

// DeepSeek 兼容余额接口
if ($route === '/user/balance') {
    balance_api_respond($client);
}

// 验证路由
if (!in_array($route, ['/chat/completions', '/responses', '/messages', '/messages/count_tokens'], true)) {
    client_api_error('接口不存在: ' . $route, 404, 'not_found');
}

$isResponses = ($route === '/responses');

// ---------- 请求体 ----------
$body = json_body();
if ($body === null) {
    client_api_error('请求体必须是合法的 JSON', 400);
}

// count_tokens 本地预检
if ($route === '/messages/count_tokens') {
    json_out(anthropic_count_tokens_response($body));
}

// ---------- 客户端日限额 ----------
$daily = (int)$client['daily_limit'];
if ($daily > 0 && client_used_today((int)$client['id']) >= $daily) {
    client_api_error('已达今日请求上限', 429, 'rate_limit_exceeded');
}
rate_hit('client:' . (int)$client['id'], date('Y-m-d'));

// ---------- 余额拦截门 ----------
$gate = billing_gate($client);
if ($gate !== null) {
    client_api_error($gate['message'], $gate['code'], $gate['type']);
}

// ---------- 流式标记 ----------
$stream = !empty($body['stream']);

// 多模态检测（chat/responses 需前置检测）
$hasMultimodal = $isAnthropic ? false : body_has_multimodal($body);

// ---------- 协议转换 ----------
require_once __DIR__ . '/protocol-convert.php';
$body = convert_to_chat_format($body, $route, $isAnthropic);
validate_messages($body['messages'] ?? [], $body);

// ---------- 模型选择 ----------
require_once __DIR__ . '/model-selector.php';
$selection = select_model($body, $keyType, $userId, $hasMultimodal);
$source = $selection['source'];
$model = $selection['model'];
$autoMode = $selection['autoMode'];
$modelTier = $selection['modelTier'];

// ---------- 请求预处理 ----------
require_once __DIR__ . '/request-prep.php';
$upstreamBody = prepare_upstream_request($body, $source, $model, $keyType, $userId, $hasMultimodal);

// ---------- 统计 + 转发 ----------
$chars = prompt_chars($body);
$t0 = microtime(true);
$reqAt = date('Y-m-d H:i:s');

if ($stream) {
    header('X-Accel-Buffering: no');
    header('Content-Type: text/event-stream');
}

$clientProtocol = $isResponses ? 'responses' : ($isAnthropic ? 'anthropic' : 'chat');
// 密钥级复读熔断开关：默认关（原样透传）；开启的密钥流式输出挂载复读检测（防模型复读死循环烧额度）
$repDetect = !empty($client['rep_detect']) ? true : false;
$resp = proxy_with_failover($source, $upstreamBody, $stream, $model, $keyType, $clientProtocol, $userId, $autoMode, $modelTier, $repDetect);
$tEnd = microtime(true);
$ms = (int)round(($tEnd - $t0) * 1000);
// 首字节延迟（TTFT）：仅流式有打点，从「发送上游」算到「首个 SSE 数据帧」。
// 非流式或未捕获记 -1，与库列默认值一致。stream_ttft_get 由 proxy-stream-pipe.php 提供。
$ttftTs = function_exists('stream_ttft_get') ? stream_ttft_get() : null;
$ttftMs = $ttftTs !== null ? max(0, (int)round(($ttftTs - $t0) * 1000)) : -1;
$r = $resp['result'];
$used = $resp['source'];
$usedModel = $resp['model'] ?? $model;

// ---------- 输出 ----------
require_once __DIR__ . '/response-handler.php';

if ($r['ok']) {
    handle_successful_response($resp, $stream, $isResponses, $isAnthropic, $client, $used, $usedModel, $ms, $chars, $reqAt, $upstreamBody, $recvTs, $t0, $tEnd, $ttftMs);
} else {
    handle_failed_response($resp, $stream, $isAnthropic, $client, $used, $usedModel, $ms, $chars, $reqAt, $upstreamBody, $recvTs, $t0, $tEnd, $ttftMs);
}

exit;
