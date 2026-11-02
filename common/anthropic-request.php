<?php
/**
 * Anthropic Messages 请求体 → 内部规范格式（OpenAI chat）
 * 入站一律先转 chat，再由 router/proxy 走同一条主干；回程由 anthropic-response.php 转回。
 */
declare(strict_types=1);

require_once __DIR__ . '/functions.php';
require_once __DIR__ . '/anthropic-tools.php';

/** 第一版不支持的 Anthropic 内容块（图片/PDF/附件/工具结果类）：明确报错，绝不静默丢弃 */
const ANTHROPIC_UNSUPPORTED_BLOCKS = [
    'image', 'document', 'pdf', 'search_result', 'code_execution_result', 'web_search_tool_result',
];

/** 扫描 Anthropic 原始请求体，出现不支持的内容块直接 400（须在协议转换前调用） */
function anthropic_unsupported_guard(array $body): void
{
    foreach ((array)($body['messages'] ?? []) as $m) {
        $content = is_array($m) ? ($m['content'] ?? null) : null;
        if (!is_array($content)) {
            continue;
        }
        foreach ($content as $part) {
            $type = (string)(is_array($part) ? ($part['type'] ?? '') : '');
            if (in_array($type, ANTHROPIC_UNSUPPORTED_BLOCKS, true)) {
                client_api_error('本网关暂不支持 ' . $type . ' 内容块（图片/PDF/附件），请移除后重试', 400, 'unsupported_content_type');
            }
        }
    }
}

/** system：字符串或 block 数组 → 纯文本（cache_control 等缓存标记按原样忽略） */
function anthropic_system_text(mixed $system): string
{
    if (is_string($system)) {
        return trim($system);
    }
    if (!is_array($system)) {
        return '';
    }
    $out = '';
    foreach ($system as $b) {
        $out .= is_array($b) ? (string)($b['text'] ?? '') : (string)$b;
    }
    return trim($out);
}

/** content 中所有 text 块拼接（字符串 content 直接返回） */
function anthropic_text_of(mixed $content): string
{
    if (is_string($content)) {
        return $content;
    }
    if (!is_array($content)) {
        return '';
    }
    $texts = [];
    foreach ($content as $b) {
        if (is_array($b) && (string)($b['type'] ?? '') === 'text') {
            $texts[] = (string)($b['text'] ?? '');
        }
    }
    return implode('', $texts);
}

/**
 * 把一条消息的 block 数组按类型分拣。
 * @return array{text:string, reasoning:string, tool_calls:array, tool_results:array}
 */
function anthropic_collect_blocks(array $blocks): array
{
    $out = ['text' => '', 'reasoning' => '', 'tool_calls' => [], 'tool_results' => []];
    foreach ($blocks as $b) {
        if (!is_array($b)) {
            continue;
        }
        $type = (string)($b['type'] ?? '');
        if ($type === 'text') {
            $out['text'] .= (string)($b['text'] ?? '');
        } elseif ($type === 'thinking' || $type === 'redacted_thinking') {
            $out['reasoning'] .= (string)($b['thinking'] ?? $b['data'] ?? '');
        } elseif ($type === 'tool_use') {
            $out['tool_calls'][] = [
                'id'   => (string)($b['id'] ?? ''),
                'type' => 'function',
                'function' => [
                    'name'      => (string)($b['name'] ?? ''),
                    'arguments' => json_encode($b['input'] ?? new stdClass(), JSON_UNESCAPED_UNICODE),
                ],
            ];
        } elseif ($type === 'tool_result') {
            $out['tool_results'][] = [
                'role'         => 'tool',
                'tool_call_id' => (string)($b['tool_use_id'] ?? ''),
                'content'      => anthropic_text_of($b['content'] ?? ''),
            ];
        }
    }
    return $out;
}

/**
 * 单条 Anthropic 消息 → chat 消息列表。
 * tool_result 必须独立成 role=tool 消息（且紧跟在前一条 assistant 的 tool_calls 之后），
 * 因此一条 user 消息可能展开成多条 chat 消息。
 */
function anthropic_message_to_chat(array $msg): array
{
    $role = (string)($msg['role'] ?? 'user');
    $content = $msg['content'] ?? '';
    if (!is_array($content)) {
        return [['role' => $role, 'content' => (string)($content ?? '')]];
    }
    $c = anthropic_collect_blocks($content);
    $out = [];
    foreach ($c['tool_results'] as $tr) {
        $out[] = $tr;
    }
    $chat = ['role' => $role, 'content' => $c['text']];
    if ($c['reasoning'] !== '') {
        $chat['reasoning_content'] = $c['reasoning'];
    }
    if ($c['tool_calls']) {
        $chat['tool_calls'] = $c['tool_calls'];
    }
    // 只有当消息有实际内容时才添加（过滤空 content 的 assistant 消息）
    if ($c['text'] !== '' || $c['tool_calls'] || $c['reasoning'] !== '') {
        $out[] = $chat;
    }
    return $out;
}

/** Anthropic /v1/messages 请求体 → OpenAI chat 请求体 */
function anthropic_request_to_chat(array $body): array
{
    anthropic_unsupported_guard($body);
    $chat = ['model' => (string)($body['model'] ?? ''), 'messages' => []];
    $system = anthropic_system_text($body['system'] ?? null);
    if ($system !== '') {
        $chat['messages'][] = ['role' => 'system', 'content' => $system];
    }
    foreach ((array)($body['messages'] ?? []) as $m) {
        if (!is_array($m)) {
            continue;
        }
        foreach (anthropic_message_to_chat($m) as $one) {
            $chat['messages'][] = $one;
        }
    }
    if (array_key_exists('max_tokens', $body)) {
        $chat['max_tokens'] = (int)$body['max_tokens'];
    }
    foreach (['temperature', 'top_p', 'stream'] as $k) {
        if (array_key_exists($k, $body)) {
            $chat[$k] = is_string($body[$k]) ? (float)$body[$k] : $body[$k];
        }
    }
    if (isset($body['stop_sequences']) && is_array($body['stop_sequences'])) {
        $chat['stop'] = array_values(array_map('strval', $body['stop_sequences']));
    }
    $tools = anthropic_tools_to_chat($body['tools'] ?? null);
    if ($tools !== null) {
        $chat['tools'] = $tools;
        $tc = anthropic_tool_choice_to_chat($body['tool_choice'] ?? null);
        if ($tc !== null) {
            $chat['tool_choice'] = $tc;
        }
    }
    return $chat;
}
