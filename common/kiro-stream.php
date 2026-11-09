<?php
/**
 * Kiro AWS Event Stream 解析 → OpenAI chat 形状（protocol=kiro 专用）
 *
 * 帧格式（大端）：
 *   4B totalLen | 4B headersLen | 4B preludeCRC | headers | payload | 4B messageCRC
 * header 项：1B nameLen | name | 1B type(7=string) | 2B valueLen | value
 *
 * 按 `:event-type` 分发：assistantResponseEvent（正文）、toolUseEvent（工具调用，
 * 分 name/input/stop 多帧）、messageMetadataEvent（收尾）。`authorization_pending`
 * 之类 OAuth 错误不在流里，流内异常用 `:message-type=exception` 表示。
 *
 * 容错：不校验 CRC（只读不验签）；半帧保留到下一块；长度字段异常时终止并上报
 * 错误，避免按错误长度无限等待。流式与非流式共用同一套帧/事件解析。
 *
 * 关联：common/kiro-upstream.php（请求构造）、common/proxy-stream-pipe.php、
 *       common/proxy-upstream.php（非流式聚合）
 */
declare(strict_types=1);

require_once __DIR__ . '/kiro-eventstream.php';

/** 取/建工具槽位（按 toolUseId，缺失回退 name） */
function kiro_tool_slot(array $doc, array &$tools, array &$order): int
{
    $id   = trim((string)($doc['toolUseId'] ?? ''));
    $name = trim((string)($doc['name'] ?? ''));
    // 续帧可能只带 input：无 id 无 name 时归到最后一个工具槽位
    if ($id === '' && $name === '' && count($tools) > 0) {
        return count($tools) - 1;
    }
    $key  = $id !== '' ? 'id:' . $id : 'name:' . $name;
    if (!isset($order[$key])) {
        $order[$key] = count($tools);
        $tools[$order[$key]] = [
            'id'        => $id !== '' ? $id : 'call_' . bin2hex(random_bytes(6)),
            'name'      => $name,
            'arguments' => '',
            'named'     => false,
        ];
    }
    if ($name !== '' && $tools[$order[$key]]['name'] === '') {
        $tools[$order[$key]]['name'] = $name;
    }
    return $order[$key];
}

/** 合成一个 chat.completion.chunk 的 SSE 帧 */
function kiro_chat_chunk(array $st, array $delta, ?string $finish = null): string
{
    $obj = [
        'id'      => $st['id'],
        'object'  => 'chat.completion.chunk',
        'created' => $st['created'],
        'model'   => $st['model'],
        'choices' => [['index' => 0, 'delta' => $delta, 'finish_reason' => $finish]],
    ];
    return 'data: ' . json_encode($obj, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
}

/** 处理一个事件并更新流状态；返回要发给客户端的 SSE 文本 */
function kiro_stream_event(array $ev, array &$st): string
{
    if ($ev['type'] === 'text') {
        $c = (string)$ev['content'];
        if ($c === $st['last']) {
            return '';
        }
        $st['last'] = $c;
        return kiro_chat_chunk($st, ['content' => $c]);
    }
    if ($ev['type'] === 'tool') {
        $doc = is_array($ev['data'] ?? null) ? $ev['data'] : [];
        $idx = kiro_tool_slot($doc, $st['tools'], $st['order']);
        $tc  = ['index' => $idx, 'type' => 'function', 'function' => []];
        if (!$st['tools'][$idx]['named'] && $st['tools'][$idx]['name'] !== '') {
            $st['tools'][$idx]['named'] = true;
            $tc['id'] = $st['tools'][$idx]['id'];
            $tc['function']['name'] = $st['tools'][$idx]['name'];
        }
        $in = kiro_tool_input($doc);
        if ($in !== '') {
            $st['tools'][$idx]['arguments'] .= $in;
            $tc['function']['arguments'] = $in;
        }
        if (!isset($tc['function']['name']) && !isset($tc['function']['arguments'])) {
            return '';
        }
        return kiro_chat_chunk($st, ['tool_calls' => [$tc]]);
    }
    if ($ev['type'] === 'meta' && !$st['done']) {
        $st['done'] = true;
        $finish = count($st['tools']) > 0 ? 'tool_calls' : 'stop';
        return kiro_chat_chunk($st, [], $finish) . "data: [DONE]\n\n";
    }
    if ($ev['type'] === 'error') {
        $st['err'] = (string)($ev['message'] ?? 'Kiro 上游返回错误');
    }
    return '';
}

/** 流式转换器：AWS Event Stream → chat SSE */
function kiro_stream_to_chat(?string &$streamErr, string $model = ''): callable
{
    $buf = '';
    $st = [
        'id'      => 'chatcmpl-' . bin2hex(random_bytes(8)),
        'created' => time(),
        'model'   => $model,
        'tools'   => [],
        'order'   => [],
        'last'    => '',
        'done'    => false,
        'err'     => null,
    ];
    return function (string $chunk) use (&$buf, &$st, &$streamErr): string {
        $buf .= $chunk;
        $out = '';
        $off = 0;
        while (($f = kiro_frame_parse($buf, $off)) !== null) {
            if (!$f['ok']) {
                $streamErr = 'Kiro 事件流帧长度异常，已终止解析';
                $buf = '';
                return $out;
            }
            $off = (int)$f['next'];
            $out .= kiro_stream_event(kiro_frame_event($f), $st);
            if ($st['err'] !== null) {
                $streamErr = (string)$st['err'];
                return $out;
            }
        }
        $buf = substr($buf, $off);
        return $out;
    };
}

/** 非流式：把事件流聚合进 $acc（正文去重、工具参数累加） */
function kiro_merge_event(array $ev, array &$acc): void
{
    if ($ev['type'] === 'text') {
        $c = (string)$ev['content'];
        if ($c !== $acc['last']) {
            $acc['last'] = $c;
            $acc['content'] .= $c;
        }
        return;
    }
    if ($ev['type'] === 'tool') {
        $doc = is_array($ev['data'] ?? null) ? $ev['data'] : [];
        $idx = kiro_tool_slot($doc, $acc['tools'], $acc['order']);
        $acc['tools'][$idx]['arguments'] .= kiro_tool_input($doc);
        return;
    }
    if ($ev['type'] === 'error') {
        $acc['error'] = (string)($ev['message'] ?? 'Kiro 上游返回错误');
    }
}

/** 非流式：整段事件流 → chat.completion JSON 字符串 */
function kiro_completion_from_events(string $raw, string $model = ''): string
{
    $acc = ['content' => '', 'last' => '', 'tools' => [], 'order' => [], 'error' => null];
    $off = 0;
    while (true) {
        $f = kiro_frame_parse($raw, $off);
        if ($f === null || !$f['ok']) {
            break;
        }
        $off = (int)$f['next'];
        kiro_merge_event(kiro_frame_event($f), $acc);
    }
    if ($acc['error'] !== null) {
        return (string)json_encode(['error' => ['message' => (string)$acc['error'], 'type' => 'upstream_error']], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    }
    if ($acc['content'] === '' && count($acc['tools']) === 0) {
        return (string)json_encode(['error' => ['message' => 'Kiro 上游返回空响应或无法解析的 Event Stream', 'type' => 'upstream_error']], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    }
    $toolCalls = [];
    foreach ($acc['tools'] as $t) {
        $toolCalls[] = [
            'id'       => (string)$t['id'],
            'type'     => 'function',
            'function' => ['name' => (string)$t['name'], 'arguments' => (string)($t['arguments'] !== '' ? $t['arguments'] : '{}')],
        ];
    }
    $message = ['role' => 'assistant', 'content' => $acc['content']];
    if (count($toolCalls) > 0) {
        $message['tool_calls'] = $toolCalls;
    }
    return (string)json_encode([
        'id'      => 'chatcmpl-' . bin2hex(random_bytes(8)),
        'object'  => 'chat.completion',
        'created' => time(),
        'model'   => $model,
        'choices' => [['index' => 0, 'message' => $message, 'finish_reason' => count($toolCalls) > 0 ? 'tool_calls' : 'stop']],
    ], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}
