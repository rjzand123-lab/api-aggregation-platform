<?php
/**
 * Trae SSE 收尾与聚合（protocol=trae 专用）
 *
 * 从 common/trae-stream.php 拆出：流式通道的「无 done 兜底收尾」与
 * 非流式通道的「整段 SSE → chat.completion」都是聚合逻辑，与主解析器
 * 职责不同，单独成文件保持单文件 ≤200 行。
 *
 * 关联：common/trae-stream-util.php（提供解析原语）
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-stream-util.php';

/** 非流式：把整段 Trae SSE 聚合成一个 chat.completion JSON 字符串 */
function trae_completion_from_sse(string $raw): string
{
    $id = 'chatcmpl-trae-' . bin2hex(random_bytes(8));
    $created = time();
    $content = '';
    $reasoning = '';
    $toolCalls = [];
    $finish = 'stop';
    $usage = null;
    $err = '';
    $sawToolCall = false;
    $toolsSent = false;
    $sawContent = false;
    $lastErrorHint = '';

    // 末尾可能没有尾随空行（被截断的流尤其常见），补一个分隔保证最后一帧被解析
    $text = $raw;
    if (!str_ends_with($text, "\n\n")) {
        $text .= "\n\n";
    }
    foreach (explode("\n\n", $text) as $frame) {
        if (trim($frame) === '') {
            continue;
        }
        [$event, $data] = trae_parse_frame($frame);
        if (!is_array($data)) {
            continue;
        }
        if ($event === 'output') {
            $reasoning .= (string)($data['reasoning_content'] ?? '');
            $rawText = (string)($data['response'] ?? '');
            if ($rawText !== '') {
                $content .= trae_sanitize_text($rawText, $toolsSent, !$sawContent);
                $sawContent = true;
            }
            if (!empty($data['tool_calls']) && is_array($data['tool_calls'])) {
                foreach (trae_normalize_tool_calls($data['tool_calls'], $sawToolCall) as $call) {
                    $idx = (int)($call['index'] ?? 0);
                    if (!isset($toolCalls[$idx])) {
                        $toolCalls[$idx] = $call;
                    } else {
                        $toolCalls[$idx]['function']['arguments'] .= (string)($call['function']['arguments'] ?? '');
                    }
                }
            }
        } elseif ($event === 'token_usage') {
            $usage = [
                'prompt_tokens'     => (int)($data['prompt_tokens'] ?? 0),
                'completion_tokens' => (int)($data['completion_tokens'] ?? 0),
                'total_tokens'      => (int)($data['total_tokens'] ?? 0),
            ];
        } elseif ($event === 'error') {
            $msg = (string)($data['message'] ?? 'Trae 上游返回错误');
            $lastErrorHint = $msg;
            $content .= "\n\n[Trae 错误] " . $msg;
        } elseif ($event === 'done') {
            $finish = $sawToolCall ? 'tool_calls' : (string)($data['finish_reason'] ?? 'stop');
        }
    }
    if ($lastErrorHint !== '' && trim($content) === '') {
        $err = $lastErrorHint;
    }
    if ($err !== '') {
        return (string)json_encode(
            ['error' => ['message' => $err, 'type' => 'upstream_error', 'code' => 'trae_upstream']],
            JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES
        );
    }
    $msg = ['role' => 'assistant', 'content' => $content];
    if ($reasoning !== '') {
        $msg['reasoning_content'] = $reasoning;
    }
    if ($toolCalls !== []) {
        ksort($toolCalls);
        $msg['tool_calls'] = array_values($toolCalls);
    }
    $resp = [
        'id'      => $id,
        'object'  => 'chat.completion',
        'created' => $created,
        'model'   => '',
        'choices' => [['index' => 0, 'message' => $msg, 'finish_reason' => $finish]],
    ];
    if ($usage !== null) {
        $resp['usage'] = $usage;
    }
    return (string)json_encode($resp, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}
