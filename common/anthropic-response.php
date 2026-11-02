<?php
/**
 * chat 响应 ⇄ Anthropic Messages 响应（非流式）
 * 出口方向：内部 chat → 客户端 Anthropic；入口方向：Anthropic 上游 → chat（供主干与日志复用）
 */
declare(strict_types=1);

require_once __DIR__ . '/anthropic-request.php';

/** 生成 Anthropic 风格 ID */
function anthropic_new_id(string $prefix = 'msg'): string
{
    return $prefix . '_' . bin2hex(random_bytes(8));
}

/** chat finish_reason → Anthropic stop_reason */
function anthropic_stop_reason(string $finish): string
{
    return match ($finish) {
        'tool_calls', 'function_call' => 'tool_use',
        'length'                      => 'max_tokens',
        default                       => 'end_turn',
    };
}

/** Anthropic stop_reason → chat finish_reason */
function anthropic_finish_reason(string $stop): string
{
    return match ($stop) {
        'tool_use'        => 'tool_calls',
        'max_tokens'      => 'length',
        'stop_sequence'   => 'stop',
        'refusal'         => 'content_filter',
        default           => 'stop',
    };
}

/** chat usage → Anthropic usage */
function anthropic_usage_from_chat(array $usage): array
{
    $out = [
        'input_tokens'  => (int)($usage['prompt_tokens'] ?? 0),
        'output_tokens' => (int)($usage['completion_tokens'] ?? 0),
    ];
    $cached = (int)($usage['prompt_tokens_details']['cached_tokens'] ?? $usage['cached_tokens'] ?? 0);
    if ($cached > 0) {
        $out['cache_read_input_tokens'] = $cached;
    }
    return $out;
}

/** Anthropic usage → chat usage */
function anthropic_usage_to_chat(array $usage): array
{
    $in  = (int)($usage['input_tokens'] ?? 0);
    $out = (int)($usage['output_tokens'] ?? 0);
    $u = [
        'prompt_tokens'     => $in,
        'completion_tokens' => $out,
        'total_tokens'      => $in + $out + (int)($usage['cache_creation_input_tokens'] ?? 0) + (int)($usage['cache_read_input_tokens'] ?? 0),
    ];
    $cached = (int)($usage['cache_read_input_tokens'] ?? 0);
    if ($cached > 0) {
        $u['prompt_tokens_details'] = ['cached_tokens' => $cached];
    }
    return $u;
}

/** chat 消息体（message/reasoning/tool_calls）→ Anthropic content 块数组 */
function chat_message_to_anthropic_blocks(array $msg): array
{
    $blocks = [];
    $reasoning = (string)($msg['reasoning_content'] ?? '');
    if ($reasoning !== '') {
        $blocks[] = ['type' => 'thinking', 'thinking' => $reasoning];
    }
    $content = $msg['content'] ?? '';
    $text = is_array($content) ? implode('', array_map(static fn($p) => (string)(is_array($p) ? ($p['text'] ?? '') : (string)$p), $content)) : (string)$content;
    if ($text !== '') {
        $blocks[] = ['type' => 'text', 'text' => $text];
    }
    foreach ((array)($msg['tool_calls'] ?? []) as $tc) {
        if (!is_array($tc)) {
            continue;
        }
        $fn = is_array($tc['function'] ?? null) ? $tc['function'] : [];
        $args = json_decode((string)($fn['arguments'] ?? ''), true);
        $blocks[] = [
            'type'  => 'tool_use',
            'id'    => (string)($tc['id'] ?? anthropic_new_id('toolu')),
            'name'  => (string)($fn['name'] ?? ''),
            'input' => is_array($args) ? $args : new stdClass(),
        ];
    }
    return $blocks ?: [['type' => 'text', 'text' => '']];
}

/** chat/completions 响应 → Anthropic /v1/messages 响应 */
function chat_response_to_anthropic(array $chat, string $model = ''): array
{
    $choice = is_array($chat['choices'][0] ?? null) ? $chat['choices'][0] : [];
    $msg = is_array($choice['message'] ?? null) ? $choice['message'] : [];
    return [
        'id'            => anthropic_new_id(),
        'type'          => 'message',
        'role'          => 'assistant',
        'model'         => $model !== '' ? $model : (string)($chat['model'] ?? ''),
        'content'       => chat_message_to_anthropic_blocks($msg),
        'stop_reason'   => anthropic_stop_reason((string)($choice['finish_reason'] ?? '')),
        'stop_sequence' => null,
        'usage'         => anthropic_usage_from_chat(is_array($chat['usage'] ?? null) ? $chat['usage'] : []),
    ];
}

/** Anthropic /v1/messages 响应 → chat/completions 响应（让主干、token 统计、日志都不必感知协议） */
function anthropic_response_to_chat(array $anth): array
{
    $c = anthropic_collect_blocks(is_array($anth['content'] ?? null) ? $anth['content'] : []);
    $msg = ['role' => 'assistant', 'content' => $c['text']];
    if ($c['reasoning'] !== '') {
        $msg['reasoning_content'] = $c['reasoning'];
    }
    if ($c['tool_calls']) {
        $msg['tool_calls'] = $c['tool_calls'];
    }
    return [
        'id'      => (string)($anth['id'] ?? anthropic_new_id()),
        'object'  => 'chat.completion',
        'created' => time(),
        'model'   => (string)($anth['model'] ?? ''),
        'choices' => [[
            'index'         => 0,
            'message'       => $msg,
            'finish_reason' => anthropic_finish_reason((string)($anth['stop_reason'] ?? '')),
        ]],
        'usage'   => anthropic_usage_to_chat(is_array($anth['usage'] ?? null) ? $anth['usage'] : []),
    ];
}

/** Anthropic 错误体 → OpenAI 风格错误体 */
function anthropic_error_to_chat_error(array $anth): array
{
    $e = is_array($anth['error'] ?? null) ? $anth['error'] : [];
    return ['error' => [
        'message' => (string)($e['message'] ?? '上游返回错误'),
        'type'    => (string)($e['type'] ?? 'upstream_error'),
        'code'    => (string)($e['type'] ?? 'upstream_error'),
    ]];
}

/**
 * Anthropic 上游的原始响应体 → chat 形状 JSON 字符串。
 * 非 Anthropic 形状（已是 chat）或解析失败时原样返回，绝不吞掉上游内容。
 */
function anthropic_body_to_chat(string $raw): string
{
    $j = json_decode($raw, true);
    if (!is_array($j)) {
        return $raw;
    }
    if (isset($j['error'])) {
        return (string)json_encode(anthropic_error_to_chat_error($j), JSON_UNESCAPED_UNICODE);
    }
    if (!isset($j['content']) && !isset($j['choices'])) {
        return $raw;
    }
    if (isset($j['choices'])) {
        return $raw;
    }
    return (string)json_encode(anthropic_response_to_chat($j), JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}
