<?php
/**
 * 响应处理：输出、日志、计费、错误处理
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/responses.php';
require_once __DIR__ . '/../common/anthropic.php';
require_once __DIR__ . '/../common/response-state.php'; // 模块 E：响应五类状态

function handle_successful_response(
    array $resp, 
    bool $stream, 
    bool $isResponses, 
    bool $isAnthropic,
    array $client,
    array $used,
    string $usedModel,
    int $ms,
    int $chars,
    string $reqAt,
    array $upstreamBody,
    float $recvTs,
    float $sentTs,
    float $respTs,
    int $ttftMs
): void {
    $r = $resp['result'];
    
    if (!$stream) {
        header('Content-Type: application/json; charset=utf-8');
        if ($isResponses) {
            $up = json_decode($r['body'], true);
            echo json_encode(responses_chat_to_response(is_array($up) ? $up : []), JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        } elseif ($isAnthropic) {
            $up = json_decode($r['body'], true);
            echo json_encode(chat_response_to_anthropic(is_array($up) ? $up : []), JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        } else {
            echo $r['body'];
        }
    }
    
    // 先结束连接，再写日志
    if (function_exists('fastcgi_finish_request')) {
        fastcgi_finish_request();
    }
    
    // token 统计
    $tokens = ['prompt' => 0, 'completion' => 0, 'cached' => 0];
    if ($r['ok']) {
        if ($stream) {
            $tokens = extract_usage_tokens($resp['usage'], true);
        } else {
            $up = json_decode($r['body'], true);
            $tokens = extract_usage_tokens(is_array($up) ? ($up['usage'] ?? null) : null, false);
            // 非流式：从完整响应体补采 finish_reason / 工具调用个数（流式在 stream-frames 采集）
            response_state_capture_meta((string)$r['body']);
        }
    }
    // 模块 E：响应完整性状态（默认不落库，response_integrity=1 才写 response_state）
    response_state_classify($r, $stream, (string)$r['body']);
    
    log_request([
        'client'       => $client,
        'source'       => $used,
        'source_key'   => $resp['source_key'] ?? null,
        'model'        => $usedModel,
        'stream'       => $stream,
        'success'      => true,
        'http'         => $r['http'],
        'ms'           => $ms,
        'ttft_ms'      => $ttftMs,
        'chars'        => $chars,
        'tokens'       => $tokens,
        'body'         => json_encode($upstreamBody, JSON_UNESCAPED_UNICODE),
        'requested_at' => $reqAt,
        'recv_ts'      => $recvTs,
        'sent_ts'      => $sentTs,
        'resp_ts'      => $respTs,
    ]);
    try {
        billing_charge($client, (int)($used['id'] ?? 0), $usedModel, $tokens, billing_last_insert_id());
    } catch (Throwable $e) {
        error_log('[billing_charge] failed: ' . $e->getMessage()); // 响应已发出，记录留痕供对账
    }
}

function handle_failed_response(
    array $resp,
    bool $stream,
    bool $isAnthropic,
    array $client,
    array $used,
    string $usedModel,
    int $ms,
    int $chars,
    string $reqAt,
    array $upstreamBody,
    float $recvTs,
    float $sentTs,
    float $respTs,
    int $ttftMs
): void {
    $r = $resp['result'];
    $diag = msg_diag_summary($upstreamBody);
    // 若本次请求发生过上下文裁剪（Trae 等有窗口上限的上游），把摘要并进诊断——
    // 否则日志里只看得到 4026，看不出「其实已经裁过还是不够」。函数不存在时跳过。
    if (function_exists('context_trim_note')) {
        $trimNote = context_trim_note();
        if ($trimNote !== '') {
            $diag .= "\n" . $trimNote;
        }
    }
    $outCode = ($r['http'] === 404) ? 502 : $r['http'];
    
    $emitError = static function (string $raw, string $fallback, int $code) use ($isAnthropic): void {
        if ($isAnthropic) {
            echo (string)json_encode(client_upstream_error($raw, $fallback, $code), JSON_UNESCAPED_UNICODE);
            return;
        }
        $up = json_decode($raw, true);
        if (is_array($up) && isset($up['error'])) {
            echo $raw;
            return;
        }
        echo (string)json_encode(['error' => ['message' => $fallback, 'type' => 'upstream_error', 'code' => $code]], JSON_UNESCAPED_UNICODE);
    };
    
    if (!$stream) {
        http_response_code($outCode ?: 502);
        header('Content-Type: application/json; charset=utf-8');
        $emitError((string)$r['body'], (string)$r['error'], $outCode ?: 502);
    } else {
        $effectiveCode = $outCode ?: 502;
        if (!headers_sent()) {
            http_response_code($effectiveCode);
            header('Content-Type: application/json; charset=utf-8');
            $emitError((string)$r['body'], (string)$r['error'], $effectiveCode);
        } elseif ($isAnthropic) {
            echo 'event: error' . "\n";
            echo 'data: ' . (string)json_encode(client_upstream_error((string)$r['body'], (string)$r['error'], $effectiveCode), JSON_UNESCAPED_UNICODE) . "\n\n";
            stream_flush();
        } else {
            echo 'error: upstream_error' . "\n";
            echo 'data: ' . (string)json_encode(['error' => ['message' => $r['error'], 'type' => 'upstream_error', 'code' => $effectiveCode]], JSON_UNESCAPED_UNICODE) . "\n\n";
            echo "data: [DONE]\n\n";
            stream_flush();
        }
    }
    
    if (function_exists('fastcgi_finish_request')) {
        fastcgi_finish_request();
    }
    
    // 模块 E：失败侧的响应完整性分类（零输出 / 错误信封 / 解析失败 / 传输中断 / 客户端断开）
    response_state_classify($r, $stream, (string)$r['body']);
    log_request([
        'client'       => $client,
        'source'       => $used,
        'source_key'   => $resp['source_key'] ?? null,
        'model'        => $usedModel,
        'stream'       => $stream,
        'success'      => false,
        'http'         => $r['http'],
        'ms'           => $ms,
        'ttft_ms'      => $ttftMs,
        'chars'        => $chars,
        'error'        => $r['error'],
        'body'         => json_encode($upstreamBody, JSON_UNESCAPED_UNICODE),
        'requested_at' => $reqAt,
        'error_body'   => $r['body'] . "\n\n=====MSG-DIAG=====\n" . $diag,
        'recv_ts'      => $recvTs,
        'sent_ts'      => $sentTs,
        'resp_ts'      => $respTs,
    ]);
}

/**
 * 消息诊断摘要
 */
function msg_diag_summary(array $body): string
{
    $msgs = $body['messages'] ?? [];
    if (!is_array($msgs)) {
        return 'messages: not-an-array';
    }
    
    $lines = ['thinking=' . json_encode($body['thinking'] ?? null) . ' reasoning_effort=' . json_encode($body['reasoning_effort'] ?? null) . ' total_messages=' . count($msgs)];
    
    foreach ($msgs as $i => $m) {
        if (!is_array($m)) {
            $lines[] = "#$i <non-array>";
            continue;
        }
        
        $role = (string)($m['role'] ?? '?');
        $content = $m['content'] ?? null;
        $hasContent = is_array($content) ? count($content) > 0 : (string)($content ?? '') !== '';
        $tc = $m['tool_calls'] ?? null;
        $rc = $m['reasoning_content'] ?? null;
        
        $flag = '';
        if ($role === 'assistant' && is_array($tc) && count($tc) > 0 && ($rc === null || $rc === '')) {
            $flag = '  <<< tool_calls WITHOUT reasoning_content';
        }
        
        $lines[] = "#$i role=$role content=" . ($hasContent ? 'Y' : 'N')
            . ' tool_calls=' . (is_array($tc) ? count($tc) : 'N')
            . ' reasoning_content=' . ($rc !== null && $rc !== '' ? 'Y' : 'N')
            . $flag;
    }
    
    return implode("\n", $lines);
}
