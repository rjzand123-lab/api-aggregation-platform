<?php
/**
 * chat SSE → Anthropic Messages SSE 事件流
 * 事件序列：message_start → content_block_start/delta/stop（可多块） → message_delta → message_stop
 * 复用 responses_emit()（同为 event+data 双行帧并 flush），避免重复实现缓冲刷新。
 */
declare(strict_types=1);

require_once __DIR__ . '/responses.php';
require_once __DIR__ . '/anthropic-response.php';

/** 打开一个内容块（先闭合上一个），返回块序号 */
function anthropic_out_block_open(array &$st, string $type, array $extra = []): void
{
    anthropic_out_block_close($st);
    $idx = $st['nextIndex'];
    $st['nextIndex']++;
    $st['openIndex'] = $idx;
    $st['openType'] = $type;
    $block = array_merge(['type' => $type], $extra);
    if ($type === 'tool_use') {
        $block['input'] = new stdClass();
    } else {
        $block[$type === 'thinking' ? 'thinking' : 'text'] = '';
    }
    responses_emit('content_block_start', ['type' => 'content_block_start', 'index' => $idx, 'content_block' => $block]);
}

/** 闭合当前内容块 */
function anthropic_out_block_close(array &$st): void
{
    if ($st['openIndex'] === null) {
        return;
    }
    responses_emit('content_block_stop', ['type' => 'content_block_stop', 'index' => $st['openIndex']]);
    $st['openIndex'] = null;
    $st['openType'] = '';
}

/** message_start + ping（懒发：首个有效增量到达时才声明消息） */
function anthropic_out_message_start(array &$st): void
{
    if ($st['started']) {
        return;
    }
    $st['started'] = true;
    responses_emit('message_start', ['type' => 'message_start', 'message' => [
        'id'            => $st['msgId'],
        'type'          => 'message',
        'role'          => 'assistant',
        'model'         => $st['model'],
        'content'       => [],
        'stop_reason'   => null,
        'stop_sequence' => null,
        'usage'         => ['input_tokens' => $st['inTokens'], 'output_tokens' => 0],
    ]]);
    responses_emit('ping', ['type' => 'ping']);
}

/** 工具调用增量：首现时开 tool_use 块，其后逐段吐 partial_json */
function anthropic_out_handle_tools(array &$st, array $tcs): void
{
    foreach ($tcs as $tc) {
        if (!is_array($tc)) {
            continue;
        }
        $ci = (int)($tc['index'] ?? 0);
        $fn = is_array($tc['function'] ?? null) ? $tc['function'] : [];
        if (!isset($st['toolMap'][$ci])) {
            anthropic_out_message_start($st);
            $name = (string)($fn['name'] ?? '');
            $id = (string)($tc['id'] ?? '') ?: anthropic_new_id('toolu');
            $blockIdx = $st['nextIndex'];
            anthropic_out_block_open($st, 'tool_use', ['id' => $id, 'name' => $name]);
            $st['toolMap'][$ci] = $blockIdx;
        }
        $partial = (string)($fn['arguments'] ?? '');
        if ($partial === '') {
            continue;
        }
        responses_emit('content_block_delta', [
            'type'  => 'content_block_delta',
            'index' => $st['toolMap'][$ci],
            'delta' => ['type' => 'input_json_delta', 'partial_json' => $partial],
        ]);
    }
}

/** 处理一个 delta：thinking / text / tool_calls */
function anthropic_out_handle_delta(array &$st, array $d): void
{
    $reasoning = (string)($d['reasoning_content'] ?? '');
    if ($reasoning !== '' && $st['openType'] !== 'thinking') {
        anthropic_out_message_start($st);
        anthropic_out_block_open($st, 'thinking');
    }
    if ($reasoning !== '') {
        responses_emit('content_block_delta', [
            'type'  => 'content_block_delta',
            'index' => $st['openIndex'],
            'delta' => ['type' => 'thinking_delta', 'thinking' => $reasoning],
        ]);
    }
    $text = $d['content'] ?? null;
    if (is_string($text) && $text !== '') {
        if ($st['openType'] !== 'text') {
            anthropic_out_message_start($st);
            anthropic_out_block_open($st, 'text');
        }
        responses_emit('content_block_delta', [
            'type'  => 'content_block_delta',
            'index' => $st['openIndex'],
            'delta' => ['type' => 'text_delta', 'text' => $text],
        ]);
    }
    if (is_array($d['tool_calls'] ?? null)) {
        anthropic_out_handle_tools($st, $d['tool_calls']);
    }
}

/** 收尾：闭合块 + message_delta(stop_reason) + message_stop。空响应也要给完整事件序列 */
function anthropic_out_finish(array &$st): void
{
    if ($st['ended']) {
        return;
    }
    $st['ended'] = true;
    anthropic_out_message_start($st);
    anthropic_out_block_close($st);
    responses_emit('message_delta', [
        'type'  => 'message_delta',
        'delta' => ['stop_reason' => anthropic_stop_reason($st['finish']), 'stop_sequence' => null],
        'usage' => ['input_tokens' => $st['inTokens'], 'output_tokens' => $st['outTokens']],
    ]);
    responses_emit('message_stop', ['type' => 'message_stop']);
}

/** 解析一帧 chat SSE（raw 为 \n\n 之间的原始文本） */
function anthropic_out_frame(array &$st, string $raw): void
{
    $data = '';
    foreach (explode("\n", $raw) as $line) {
        if (strncmp($line, 'data:', 5) === 0) {
            $data = trim(substr($line, 5));
            break;
        }
    }
    if ($data === '') {
        return;
    }
    if ($data === '[DONE]') {
        anthropic_out_finish($st);
        return;
    }
    $j = json_decode($data, true);
    if (!is_array($j)) {
        return;
    }
    if ($st['model'] === '' && isset($j['model'])) {
        $st['model'] = (string)$j['model'];
    }
    $u = is_array($j['usage'] ?? null) ? $j['usage'] : [];
    if (isset($u['prompt_tokens'])) {
        $st['inTokens'] = (int)$u['prompt_tokens'];
    }
    if (isset($u['completion_tokens'])) {
        $st['outTokens'] = (int)$u['completion_tokens'];
    }
    $ch = is_array($j['choices'][0] ?? null) ? $j['choices'][0] : [];
    $fr = $ch['finish_reason'] ?? null;
    if (is_string($fr) && $fr !== '') {
        $st['finish'] = $fr;
    }
    if (is_array($ch['delta'] ?? null)) {
        anthropic_out_handle_delta($st, $ch['delta']);
    }
}

/**
 * 返回流式转换回调：吃 chat SSE 原始 chunk，吐 Anthropic 事件流。
 * @param string $model 上游模型名（chunk 未带 model 时用作兜底）
 */
function chat_stream_to_anthropic(string $model = ''): callable
{
    $st = [
        'buf' => '', 'started' => false, 'ended' => false, 'openIndex' => null, 'openType' => '',
        'nextIndex' => 0, 'toolMap' => [], 'finish' => '', 'inTokens' => 0, 'outTokens' => 0,
        'model' => $model, 'msgId' => anthropic_new_id(),
    ];
    return function ($chunk) use (&$st): int {
        $st['buf'] .= (string)$chunk;
        while (($pos = strpos($st['buf'], "\n\n")) !== false) {
            $raw = substr($st['buf'], 0, $pos);
            $st['buf'] = substr($st['buf'], $pos + 2);
            anthropic_out_frame($st, $raw);
        }
        return strlen((string)$chunk);
    };
}
