<?php
/**
 * chat 请求体 → Anthropic Messages 上游请求体（上游 protocol=anthropic 时使用）
 * 转发头：x-api-key + anthropic-version（Anthropic 不接受 Authorization: Bearer 形式的官方写法）
 */
declare(strict_types=1);

require_once __DIR__ . '/anthropic-request.php';
require_once __DIR__ . '/anthropic-response.php';

/** Anthropic 协议版本头（官方固定值，非配置项） */
define('ANTHROPIC_VERSION', '2023-06-01');

/** 该源的上游是否 Anthropic Messages 协议（列缺失/历史数据一律按 openai 处理） */
function upstream_is_anthropic(array $source): bool
{
    return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'anthropic';
}

/** Anthropic 上游请求头 */
function anthropic_upstream_headers(string $upstreamKey): array
{
    return [
        'Content-Type: application/json',
        'x-api-key: ' . $upstreamKey,
        'anthropic-version: ' . ANTHROPIC_VERSION,
        'User-Agent: api-gateway/1.0',
    ];
}

/** chat tool_calls → assistant 消息里的 tool_use 块 */
function chat_tool_calls_to_anthropic(array $toolCalls): array
{
    $blocks = [];
    foreach ($toolCalls as $tc) {
        if (!is_array($tc)) {
            continue;
        }
        $fn = is_array($tc['function'] ?? null) ? $tc['function'] : [];
        $args = json_decode((string)($fn['arguments'] ?? ''), true);
        $blocks[] = [
            'type'  => 'tool_use',
            'id'    => (string)($tc['id'] ?? '') ?: anthropic_new_id('toolu'),
            'name'  => (string)($fn['name'] ?? ''),
            'input' => is_array($args) ? $args : new stdClass(),
        ];
    }
    return $blocks;
}

/** 把单条 chat 消息转成 Anthropic 消息（可能为空数组=已并入 system） */
function chat_message_to_anthropic(array $m): array
{
    $role = (string)($m['role'] ?? 'user');
    $content = $m['content'] ?? '';
    if ($role === 'system' || $role === 'developer') {
        return ['system' => (string)(is_array($content) ? anthropic_text_of($content) : $content)];
    }
    if ($role === 'tool') {
        return ['tool_result' => [
            'type'        => 'tool_result',
            'tool_use_id' => (string)($m['tool_call_id'] ?? ''),
            'content'     => (string)(is_array($content) ? anthropic_text_of($content) : $content),
        ]];
    }
    $blocks = [];
    $reasoning = (string)($m['reasoning_content'] ?? '');
    if ($role === 'assistant' && $reasoning !== '') {
        $blocks[] = ['type' => 'thinking', 'thinking' => $reasoning];
    }
    $text = is_array($content) ? anthropic_text_of($content) : (string)$content;
    if ($text !== '') {
        $blocks[] = ['type' => 'text', 'text' => $text];
    }
    if (is_array($m['tool_calls'] ?? null)) {
        foreach (chat_tool_calls_to_anthropic($m['tool_calls']) as $b) {
            $blocks[] = $b;
        }
    }
    if (!$blocks) {
        $blocks[] = ['type' => 'text', 'text' => ' ']; // Anthropic 拒绝空 content
    }
    return ['message' => ['role' => $role === 'assistant' ? 'assistant' : 'user', 'content' => $blocks]];
}

/** chat messages → [system, anthropic messages]；连续的 tool 结果并入同一条 user 消息 */
function chat_messages_to_anthropic(array $messages): array
{
    $system = '';
    $out = [];
    foreach ($messages as $m) {
        if (!is_array($m)) {
            continue;
        }
        $r = chat_message_to_anthropic($m);
        if (isset($r['system'])) {
            $system = $system === '' ? $r['system'] : $system . "\n" . $r['system'];
            continue;
        }
        if (isset($r['tool_result'])) {
            $last = $out ? array_key_last($out) : null;
            if ($last !== null && ($out[$last]['role'] ?? '') === 'user') {
                $out[$last]['content'][] = $r['tool_result'];
            } else {
                $out[] = ['role' => 'user', 'content' => [$r['tool_result']]];
            }
            continue;
        }
        $out[] = $r['message'];
    }
    return ['system' => trim($system), 'messages' => $out];
}

/** chat tools → Anthropic tools（input_schema 必填，缺失时补空对象 schema） */
function chat_tools_to_anthropic(array $tools): array
{
    $out = [];
    foreach (normalize_tools($tools) ?? [] as $t) {
        $fn = is_array($t['function'] ?? null) ? $t['function'] : [];
        $params = is_array($fn['parameters'] ?? null) ? $fn['parameters'] : [];
        if (!isset($params['type'])) {
            $params = array_merge(['type' => 'object', 'properties' => new stdClass()], $params);
        }
        $out[] = [
            'name'         => (string)($fn['name'] ?? ''),
            'description'  => (string)($fn['description'] ?? ''),
            'input_schema' => $params,
        ];
    }
    return $out;
}

/** chat tool_choice → Anthropic tool_choice */
function chat_tool_choice_to_anthropic(mixed $tc): ?array
{
    if (is_string($tc)) {
        return match ($tc) {
            'none'     => ['type' => 'none'],
            'required' => ['type' => 'any'],
            default    => ['type' => 'auto'],
        };
    }
    if (is_array($tc) && ($tc['type'] ?? '') === 'function') {
        return ['type' => 'tool', 'name' => (string)($tc['function']['name'] ?? '')];
    }
    return null;
}

/** chat 请求体 → Anthropic 上游请求体（只带 Anthropic 认的字段，OpenAI 专有参数丢弃） */
function chat_request_to_anthropic(array $chat): array
{
    $msgs = chat_messages_to_anthropic(is_array($chat['messages'] ?? null) ? $chat['messages'] : []);
    $body = [
        'model'      => (string)($chat['model'] ?? ''),
        'max_tokens' => (int)($chat['max_tokens'] ?? $chat['max_completion_tokens'] ?? 4096),
        'messages'   => $msgs['messages'],
    ];
    if ($msgs['system'] !== '') {
        $body['system'] = $msgs['system'];
    }
    if (!empty($chat['stream'])) {
        $body['stream'] = true;
    }
    foreach (['temperature', 'top_p'] as $k) {
        if (isset($chat[$k]) && is_numeric($chat[$k])) {
            $body[$k] = $chat[$k] + 0;
        }
    }
    if (isset($chat['stop']) && is_array($chat['stop'])) {
        $body['stop_sequences'] = array_values(array_map('strval', $chat['stop']));
    }
    if (is_array($chat['tools'] ?? null) && $chat['tools']) {
        $body['tools'] = chat_tools_to_anthropic($chat['tools']);
        $tc = chat_tool_choice_to_anthropic($chat['tool_choice'] ?? null);
        if ($tc !== null) {
            $body['tool_choice'] = $tc;
        }
    }
    return $body;
}
