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
// 归一前的原始体：供模块 C 对比「system 是否丢失 / 角色顺序是否被打乱」
$rawBody = $body;
$body = convert_to_chat_format($body, $route, $isAnthropic);
validate_messages($body['messages'] ?? [], $body);

// ---------- 质量保障钩子（P1/P2）：入站结构诊断 + 协议校验 ----------
// 客户端协议在这里一次算好：后面既用于日志的 protocol_in，也用于 upstream 输出协议。
// 细节见 v1/quality-hooks.php（默认只记录；protocol_validate=1 才拦截非法 tool 配对）。
$clientProtocol = $isResponses ? 'responses' : ($isAnthropic ? 'anthropic' : 'chat');
require_once __DIR__ . '/quality-hooks.php';
quality_hook_request($body, $clientProtocol, $rawBody);

// ---------- 限流等待（流式不结束对话） ----------
// 上游 429/源冷却时，流式请求不再直接回 429：发 SSE 注释行保活并等待配额恢复后继续。
// 非流式请求不做长时间等待（会占满 worker 且客户端会超时），维持原有的快速失败语义。
require_once __DIR__ . '/model-selector.php';
require_once __DIR__ . '/../common/wait-no-source.php';
if ($stream) {
    header('X-Accel-Buffering: no');
    header('Content-Type: text/event-stream');
}
$GLOBALS['V1_WAIT_NO_SOURCE'] = $stream;
$waitedSec = 0;
$limitChecked = false;
$slotToken = '';
$chars = prompt_chars($body);
$reqAt = date('Y-m-d H:i:s');
$selection = null;
$resp = null;

while (true) {
    // 1) 选源：冷却/无可用源时（流式）等待后重试
    try {
        $selection = select_model($body, $keyType, $userId, $hasMultimodal);
    } catch (NoSourceException $e) {
        // 等待上限：冷却时间太长、或累计等待过久，就别再挂着连接了。
        // 无限等待在客户端看来就是「服务器卡死」，还会白占 PHP worker。
        if ($e->retryAfter > V1_WAIT_MAX_TRY || $waitedSec >= V1_WAIT_MAX_TOTAL) {
            v1_wait_give_up($waitedSec, $e->retryAfter);
        }
        if (!v1_stream_wait_comment($waitedSec, $e->retryAfter)) { exit; }
        continue;
    }
    $source = $selection['source'];
    $model = $selection['model'];
    $autoMode = $selection['autoMode'];
    $modelTier = $selection['modelTier'];

    // 2) 等级限速（账号 + IP + 并发）：只做一次，等待重试不重复计数
    if (!$limitChecked) {
        require_once __DIR__ . '/../common/user-levels.php';
        require_once __DIR__ . '/../common/rate-limit-redis.php';
        $level = user_level_of($userId);
        $exempt = $level === 3 && $userId !== null
            && (int)($source['user_id'] ?? 0) === $userId
            && (int)($source['tier'] ?? -1) === 3;
        if (!$exempt) {
            $rpm = user_level_rpm($level);
            $ipRpm = $rpm > 0 ? $rpm * 2 : 0; // 同一出口 IP 多密钥时给 2 倍余量，仍能拦住换号
            $acctWin = rl_window_allow('acct:' . (int)$client['id'], $rpm);
            if (!$acctWin['allowed']) {
                v1_rate_limit_reject($acctWin['retry_after'], '本密钥每分钟请求数');
            }
            $ipVal = function_exists('client_ip') ? client_ip() : (string)($_SERVER['REMOTE_ADDR'] ?? '');
            $ipWin = rl_window_allow('ip:' . $ipVal, $ipRpm);
            if (!$ipWin['allowed']) {
                v1_rate_limit_reject($ipWin['retry_after'], '本 IP 每分钟请求数');
            }
            $conc = user_level_conc($level);
            $slot = rl_conc_acquire((int)$client['id'], $conc);
            if (!$slot['allowed']) {
                v1_rate_limit_reject(1, '并发请求数');
            }
            $slotToken = (string)($slot['token'] ?? '');
            if ($slotToken !== '') {
                // 兜底：脚本异常退出时也要释放
                register_shutdown_function(static function () use ($client, $slotToken): void {
                    rl_conc_release((int)$client['id'], $slotToken);
                });
            }
        }
        $limitChecked = true;
    }

    // 3) 请求预处理 + 转发
    require_once __DIR__ . '/request-prep.php';
    $upstreamBody = prepare_upstream_request($body, $source, $model, $keyType, $userId, $hasMultimodal);
    // ---------- 质量保障钩子（P1/P3/P2/P4）：出站前处理 ----------
    // 顺序按设计第 4 章：⑧ 上下文预算/裁剪 → 记录实际发送形态 → ⑦ 参数分级 → ⑤ 身份。
    // 默认全部「只观察」：透明模式不裁剪、参数只记档案、身份只记录。
    $upstreamBody = quality_hook_upstream($upstreamBody, $source, $model, $body, $client);
    $t0 = microtime(true);
    // 密钥级复读熔断开关：默认关（原样透传）；开启的密钥流式输出挂载复读检测（防模型复读死循环烧额度）
    $repDetect = !empty($client['rep_detect']) ? true : false;
    $resp = proxy_with_failover($source, $upstreamBody, $stream, $model, $keyType, $clientProtocol, $userId, $autoMode, $modelTier, $repDetect);

    // 4) 上游 429（全部密钥打满）：流式继续等待后重试整次请求，绝不把 429 丢给客户端
    if ($stream && empty($resp['result']['ok']) && (int)($resp['result']['http'] ?? 0) === 429) {
        if (!v1_stream_wait_comment($waitedSec, 8, '上游限流')) { exit; }
        continue;
    }
    break;
}

// 上游已结束，立刻释放并发槽位：若等脚本 shutdown 才释放，客户端收到响应后紧接着发的下一个请求
// 可能撞上尚未释放的旧槽位（实测背靠背请求会误报并发超限）。
if ($slotToken !== '') {
    rl_conc_release((int)$client['id'], $slotToken);
    $slotToken = '';
}
$tEnd = microtime(true);
$ms = (int)round(($tEnd - $t0) * 1000);
// 首字节延迟（TTFT）：仅流式有打点，从「发送上游」算到「首个 SSE 数据帧」。
// 非流式或未捕获记 -1，与库列默认值一致。stream_ttft_get 由 proxy-stream-pipe.php 提供。
$ttftTs = function_exists('stream_ttft_get') ? stream_ttft_get() : null;
$ttftMs = $ttftTs !== null ? max(0, (int)round(($ttftTs - $t0) * 1000)) : -1;
$r = $resp['result'];
$used = $resp['source'];
$usedModel = $resp['model'] ?? $model;

// ---------- 质量保障钩子（P4）：身份变更留痕 ----------
// 换源/换模型会写 identity_change_reason；model_identity_guard=1 时拦截「显式指定却被换模型」。
// 响应五类状态由 response-handler 在写完响应后判定（客户端断开只有那时才准确）。
quality_hook_response($resp, $source, $model, !empty($autoMode));

// ---------- 输出 ----------
require_once __DIR__ . '/response-handler.php';

if ($r['ok']) {
    handle_successful_response($resp, $stream, $isResponses, $isAnthropic, $client, $used, $usedModel, $ms, $chars, $reqAt, $upstreamBody, $recvTs, $t0, $tEnd, $ttftMs);
} else {
    handle_failed_response($resp, $stream, $isAnthropic, $client, $used, $usedModel, $ms, $chars, $reqAt, $upstreamBody, $recvTs, $t0, $tEnd, $ttftMs);
}

exit;

/**
 * 等级限速命中：429 + Retry-After，明确告知是哪个维度、多久恢复。
 * 客户端（尤其 AI 工具）会按 Retry-After 退避，而不是把 429 当成服务不可用。
 */
function v1_rate_limit_reject(int $retryAfter, string $dimension): never
{
    $retryAfter = max(1, min(60, $retryAfter));
    header('Retry-After: ' . $retryAfter);
    client_api_error('已达本档请求上限（' . $dimension . '），约 ' . $retryAfter . ' 秒后自动恢复', 429, 'rate_limit_exceeded');
}

/**
 * 流式等待：发 SSE 注释行保活（客户端不会看到正文，但连接不断），累计等待秒数后返回是否仍可继续。
 * 客户端断开返回 false，由调用方 exit，避免白占 PHP worker。
 */
/**
 * 等待上游配额恢复超时：在已开启的 SSE 流里发一条 error 事件 + [DONE] 收尾。
 * 客户端能立刻知道「限流未恢复、该稍后重试」，而不是傻等到自己超时（表现为无响应）。
 * Retry-After 通过错误 message 与 code 一并给出。
 */
function v1_wait_give_up(int $waited, int $retryAfter, string $why = '上游限流'): never
{
    $retry = max(1, $retryAfter);
    $msg = sprintf('%s未恢复：已等待 %d 秒，建议 %d 秒后重试', $why, $waited, $retry);
    // 还没开始输出 → 直接按 HTTP 429 返回（客户端能拿到标准限流语义 + Retry-After）
    if (!headers_sent()) {
        http_response_code(429);
        header('Content-Type: application/json; charset=utf-8');
        header('Retry-After: ' . $retry);
        echo (string)json_encode([
            'error' => ['message' => $msg, 'type' => 'rate_limit_error', 'code' => 429],
        ], JSON_UNESCAPED_UNICODE);
        exit;
    }
    // 已经在 SSE 流里 → 发 error 帧 + [DONE] 收尾，避免客户端只看到半截流
    echo 'data: ' . (string)json_encode([
        'error' => ['message' => $msg, 'type' => 'rate_limit_error', 'code' => 429],
    ], JSON_UNESCAPED_UNICODE) . "\n\n";
    echo "data: [DONE]\n\n";
    if (ob_get_level() > 0) {
        @ob_flush();
    }
    flush();
    exit;
}

function v1_stream_wait_comment(int &$waited, int $suggest, string $why = '上游限流'): bool
{
    // 缩短等待节奏：前 2 分钟每 3~6 秒探测一次；持续更久才放宽到 12 秒，避免频繁输出但也不干等
    $wait = $waited < 120 ? max(3, min(6, $suggest)) : max(6, min(12, $suggest));
    $waited += $wait;
    if (connection_aborted()) {
        return false;
    }
    echo ': ' . $why . '，' . $wait . ' 秒后自动重试（已等待 ' . $waited . ' 秒）' . "\n\n";
    if (ob_get_level() > 0) {
        @ob_flush();
    }
    flush();
    sleep($wait);
    return !connection_aborted();
}
