<?php
/**
 * Qoder SSE 解析 → OpenAI chat 形状（protocol=qoder 专用）
 *
 * Qoder 的 `data:` 是双层信封：
 *   data:{"statusCodeValue":200,"body":"{\"choices\":[...]}"}
 * body 是**字符串**，里面才是 OpenAI chunk；流末内层 body 为 "[DONE]"，
 * 另有 event:finish 事件（忽略）。
 *
 * 本文件：解信封（错误/配额/控制哨兵）、流式转换器、非流式聚合（请求构造见 qoder-upstream）。 */
declare(strict_types=1);

/** 解开一层 Qoder 信封。@return array{kind:string,chunk?:array,code?:int,message?:string} kind: chunk|done|error|ignore */
function qoder_unwrap_event(string $raw): array
{
    $text = trim($raw);
    if ($text === '') {
        return ['kind' => 'ignore'];
    }
    if ($text === '[DONE]') {
        return ['kind' => 'done'];
    }
    if ($text === '[NOT_EXCEED_QUOTA]' || str_starts_with($text, '[NOTIFICATIONS]')) {
        return ['kind' => 'ignore'];
    }
    if (str_starts_with($text, '[EXCEED_QUOTA]')) {
        return ['kind' => 'error', 'code' => 429, 'message' => 'Qoder 额度已用尽（EXCEED_QUOTA）'];
    }
    $env = json_decode($text, true);
    if (!is_array($env)) {
        return ['kind' => 'ignore'];
    }
    if (isset($env['statusCodeValue'], $env['body'])) {
        $code = (int)$env['statusCodeValue'];
        if ($code !== 200) {
            $detail = is_string($env['body']) ? $env['body'] : (string)json_encode($env['body']);
            return ['kind' => 'error', 'code' => $code, 'message' => 'Qoder 上游 ' . $code . '：' . mb_substr($detail, 0, 300)];
        }
        $inner = $env['body'];
        if (is_array($inner)) {
            return ['kind' => 'chunk', 'chunk' => $inner];
        }
        $inner = trim((string)$inner);
        if ($inner === '') {
            return ['kind' => 'ignore'];
        }
        if ($inner === '[DONE]') {
            return ['kind' => 'done'];
        }
        if (str_starts_with($inner, '[')) {
            return ['kind' => 'ignore']; // 其余控制哨兵
        }
        $chunk = json_decode($inner, true);
        return is_array($chunk) ? ['kind' => 'chunk', 'chunk' => $chunk] : ['kind' => 'ignore'];
    }
    if (is_array($env['choices'] ?? null)) {
        return ['kind' => 'chunk', 'chunk' => $env];
    }
    return ['kind' => 'ignore'];
}

/** 取一个 SSE 帧里的 data 内容（多行 data 用换行拼接） */
function qoder_frame_data(string $frame): string
{
    $lines = [];
    foreach (preg_split('/\r?\n/', $frame) ?: [] as $line) {
        if (str_starts_with($line, 'data:')) {
            $lines[] = ltrim(substr($line, 5), ' ');
        }
    }
    return implode("\n", $lines);
}

/** 流式转换器：Qoder SSE → OpenAI chat SSE；业务错误写 $streamErr 按失败上报 */
function qoder_stream_to_chat(?string &$streamErr): callable
{
    $buf = '';
    return function (string $chunk) use (&$buf, &$streamErr): string {
        $buf .= $chunk;
        $out = '';
        while (($pos = strpos($buf, "\n\n")) !== false) {
            $data = qoder_frame_data(substr($buf, 0, $pos));
            $buf = substr($buf, $pos + 2);
            if ($data === '') {
                continue;
            }
            $ev = qoder_unwrap_event($data);
            if ($ev['kind'] === 'chunk') {
                $out .= 'data: ' . json_encode($ev['chunk'], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
            } elseif ($ev['kind'] === 'done') {
                $out .= "data: [DONE]\n\n";
            } elseif ($ev['kind'] === 'error') {
                $streamErr = (string)($ev['message'] ?? 'Qoder 上游返回错误');
                return '';
            }
        }
        return $out;
    };
}

/** 合并一个 chunk 到聚合器（非流式用）：正文/思考链/tool_calls/用量 */
function qoder_merge_chunk(array $chunk, array &$acc): void
{
    if (isset($chunk['id'])) {
        $acc['id'] = (string)$chunk['id'];
    }
    if (isset($chunk['model'])) {
        $acc['model'] = (string)$chunk['model'];
    }
    if (isset($chunk['created'])) {
        $acc['created'] = (int)$chunk['created'];
    }
    if (is_array($chunk['usage'] ?? null)) {
        $acc['usage'] = $chunk['usage'];
    }
    $choice = is_array($chunk['choices'] ?? null) ? ($chunk['choices'][0] ?? null) : null;
    if (!is_array($choice)) {
        return;
    }
    $delta = is_array($choice['delta'] ?? null) ? $choice['delta'] : [];
    foreach (['content', 'reasoning_content'] as $k) {
        if (is_string($delta[$k] ?? null) && $delta[$k] !== '') {
            $acc[$k] .= $delta[$k];
        }
    }
    if (is_array($delta['tool_calls'] ?? null)) {
        foreach ($delta['tool_calls'] as $i => $tc) {
            if (!is_array($tc)) {
                continue;
            }
            $idx = (int)($tc['index'] ?? $i);
            $acc['tool_calls'][$idx] ??= ['id' => '', 'type' => 'function', 'function' => ['name' => '', 'arguments' => '']];
            if (isset($tc['id'])) {
                $acc['tool_calls'][$idx]['id'] .= (string)$tc['id'];
            }
            if (isset($tc['function']['name'])) {
                $acc['tool_calls'][$idx]['function']['name'] .= (string)$tc['function']['name'];
            }
            if (isset($tc['function']['arguments'])) {
                $acc['tool_calls'][$idx]['function']['arguments'] .= (string)$tc['function']['arguments'];
            }
        }
    }
    if (!empty($choice['finish_reason'])) {
        $acc['finish_reason'] = (string)$choice['finish_reason'];
    }
}

/** 非流式：把整段 Qoder SSE 聚合成一个 chat.completion JSON 字符串 */
function qoder_completion_from_sse(string $raw): string
{
    $acc = [
        'id' => '', 'model' => '', 'created' => time(), 'usage' => null,
        'content' => '', 'reasoning_content' => '', 'tool_calls' => [], 'finish_reason' => 'stop',
    ];
    $normalized = str_replace("\r\n", "\n", $raw);
    $err = '';
    foreach (explode("\n\n", $normalized) as $frame) {
        $ev = qoder_unwrap_event(qoder_frame_data($frame));
        if ($ev['kind'] === 'done') {
            break;
        }
        if ($ev['kind'] === 'error') {
            $err = (string)($ev['message'] ?? 'Qoder 上游返回错误');
            break;
        }
        if ($ev['kind'] === 'chunk') {
            qoder_merge_chunk($ev['chunk'], $acc);
        }
    }
    if ($err !== '') {
        // 上游把业务错误藏在 HTTP 200 的信封里；非流式也必须让客户端看见，不能伪装成空回复
        return (string)json_encode(['error' => ['message' => $err, 'type' => 'upstream_error', 'code' => 'qoder_upstream']], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    }
    $message = ['role' => 'assistant', 'content' => $acc['content']];
    if ($acc['reasoning_content'] !== '') {
        $message['reasoning_content'] = $acc['reasoning_content'];
    }
    if (count($acc['tool_calls']) > 0) {
        $message['tool_calls'] = array_values($acc['tool_calls']);
    }
    $out = [
        'id'      => 'chatcmpl-' . ($acc['id'] !== '' ? preg_replace('/[^A-Za-z0-9_-]/', '', $acc['id']) : bin2hex(random_bytes(8))),
        'object'  => 'chat.completion',
        'created' => $acc['created'],
        'model'   => $acc['model'] !== '' ? $acc['model'] : '',
        'choices' => [[
            'index'         => 0,
            'message'       => $message,
            'finish_reason' => $acc['finish_reason'],
        ]],
    ];
    if (is_array($acc['usage'])) {
        $out['usage'] = $acc['usage'];
    }
    return (string)json_encode($out, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}
