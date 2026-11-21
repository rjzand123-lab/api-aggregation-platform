<?php
/**
 * Anthropic 流式事件处理器：将 Anthropic SSE 事件转换为 chat SSE 帧
 */
declare(strict_types=1);

require_once __DIR__ . '/anthropic-response.php';

/** 生成一个 chat.completion.chunk SSE 帧 */
function anthropic_in_chunk(array &$st, array $delta, ?string $finish, ?array $usage = null): string
{
    $obj = [
        'id'      => $st['id'],
        'object'  => 'chat.completion.chunk',
        'created' => $st['created'],
        'model'   => $st['model'],
        'choices' => [['index' => 0, 'delta' => (object)$delta, 'finish_reason' => $finish]],
    ];
    if ($usage !== null) {
        $obj['usage'] = $usage;
    }
    return 'data: ' . json_encode($obj, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
}

/** message_start：记录 id/model/输入 token，先发一个带 role 的帧让客户端建好消息壳 */
function anthropic_in_start(array &$st, array $j): string
{
    $m = is_array($j['message'] ?? null) ? $j['message'] : [];
    $st['id'] = (string)($m['id'] ?? $st['id']);
    $st['model'] = (string)($m['model'] ?? $st['model']);
    $u = is_array($m['usage'] ?? null) ? $m['usage'] : [];
    if (isset($u['input_tokens'])) {
        $st['inTokens'] = (int)$u['input_tokens'];
    }
    return anthropic_in_chunk($st, ['role' => 'assistant'], null);
}

/** content_block_start：tool_use 块要映射成 chat 的 tool_calls 序号 */
function anthropic_in_block_start(array &$st, array $j): string
{
    $b = is_array($j['content_block'] ?? null) ? $j['content_block'] : [];
    if ((string)($b['type'] ?? '') !== 'tool_use') {
        return '';
    }
    $blockIdx = (int)($j['index'] ?? 0);
    $ord = $st['nextTool']++;
    $st['toolMap'][$blockIdx] = $ord;
    return anthropic_in_chunk($st, ['tool_calls' => [[
        'index'   => $ord,
        'id'      => (string)($b['id'] ?? '') ?: ('call_' . $ord),
        'type'    => 'function',
        'function' => ['name' => (string)($b['name'] ?? ''), 'arguments' => ''],
    ]]], null);
}

/** content_block_delta：text_delta / thinking_delta / input_json_delta */
function anthropic_in_block_delta(array &$st, array $j): string
{
    $d = is_array($j['delta'] ?? null) ? $j['delta'] : [];
    $type = (string)($d['type'] ?? '');
    if ($type === 'text_delta') {
        $t = (string)($d['text'] ?? '');
        return $t === '' ? '' : anthropic_in_chunk($st, ['content' => $t], null);
    }
    if ($type === 'thinking_delta') {
        $t = (string)($d['thinking'] ?? '');
        return $t === '' ? '' : anthropic_in_chunk($st, ['reasoning_content' => $t], null);
    }
    if ($type === 'input_json_delta') {
        $blockIdx = (int)($j['index'] ?? 0);
        $partial = (string)($d['partial_json'] ?? '');
        if ($partial === '' || !isset($st['toolMap'][$blockIdx])) {
            return '';
        }
        return anthropic_in_chunk($st, ['tool_calls' => [[
            'index'    => $st['toolMap'][$blockIdx],
            'function' => ['arguments' => $partial],
        ]]], null);
    }
    return '';
}

/** message_delta：只收集 stop_reason 与输出 token，收尾时统一发 */
function anthropic_in_message_delta(array &$st, array $j): string
{
    $d = is_array($j['delta'] ?? null) ? $j['delta'] : [];
    $sr = (string)($d['stop_reason'] ?? '');
    if ($sr !== '') {
        $st['finish'] = anthropic_finish_reason($sr);
    }
    $u = is_array($j['usage'] ?? null) ? $j['usage'] : [];
    if (isset($u['output_tokens'])) {
        $st['outTokens'] = (int)$u['output_tokens'];
    }
    return '';
}

/** message_stop：发带 finish_reason + usage 的末帧，再补 [DONE] */
function anthropic_in_stop(array &$st): string
{
    if ($st['ended']) {
        return '';
    }
    $st['ended'] = true;
    $usage = [
        'prompt_tokens'     => $st['inTokens'],
        'completion_tokens' => $st['outTokens'],
        'total_tokens'      => $st['inTokens'] + $st['outTokens'],
    ];
    $finish = $st['finish'] === '' ? 'stop' : $st['finish'];
    return anthropic_in_chunk($st, [], $finish, $usage) . "data: [DONE]\n\n";
}

/** error 事件：记录原因并终止（HTTP 已是 200，只能靠中断让上层按失败处理） */
function anthropic_in_error(array &$st, array $j, ?string &$streamErr): string
{
    $e = is_array($j['error'] ?? null) ? $j['error'] : [];
    $streamErr = '上游流式返回错误：' . trim((string)($e['message'] ?? '未知错误'));
    $st['ended'] = true;
    return '';
}

/** 分发一个 Anthropic 事件 */
function anthropic_in_event(array &$st, string $event, array $j, ?string &$streamErr): string
{
    return match ($event) {
        'message_start'       => anthropic_in_start($st, $j),
        'content_block_start'  => anthropic_in_block_start($st, $j),
        'content_block_delta' => anthropic_in_block_delta($st, $j),
        'message_delta'       => anthropic_in_message_delta($st, $j),
        'message_stop'        => anthropic_in_stop($st),
        'error'               => anthropic_in_error($st, $j, $streamErr),
        default               => '',
    };
}

/** 处理 SSE 帧文本（可能含 event:/data: 行），产出对应 chat SSE 帧 */
function anthropic_in_frame(array &$st, string $raw, ?string &$streamErr): string
{
    $event = '';
    $data = '';
    foreach (explode("\n", $raw) as $line) {
        if (strncmp($line, 'event:', 6) === 0) {
            $event = trim(substr($line, 6));
        } elseif (strncmp($line, 'data:', 5) === 0) {
            $data .= trim(substr($line, 5));
        }
    }
    if ($data === '' || $data === '[DONE]') {
        return $data === '[DONE]' ? anthropic_in_stop($st) : '';
    }
    $j = json_decode($data, true);
    if (!is_array($j)) {
        return '';
    }
    if ($event === '') {
        $event = (string)($j['type'] ?? '');
    }
    return anthropic_in_event($st, $event, $j, $streamErr);
}
