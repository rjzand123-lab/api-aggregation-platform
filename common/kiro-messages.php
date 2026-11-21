<?php
/**
 * Kiro 请求体消息/工具映射（protocol=kiro 专用）
 *
 * OpenAI messages → Kiro conversationState 的 history + currentMessage：
 * Kiro 要求 user/assistant 交替，连续同角色合并；system 提示合并进首条 user。
 * tools 为空时注入 no_tool_available 占位工具（上游对空数组直接报错）。
 *
 * 关联：common/kiro-upstream.php（地址/请求头/组装）、common/kiro-eventstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/kiro-auth.php';

/** OpenAI message content（字符串或 parts[]）→ 纯文本 */
function kiro_text(mixed $content): string
{
    if (is_string($content)) {
        return $content;
    }
    if (!is_array($content)) {
        return '';
    }
    $out = [];
    foreach ($content as $p) {
        if (is_array($p) && ($p['type'] ?? '') === 'text' && is_string($p['text'] ?? null)) {
            $out[] = $p['text'];
        }
    }
    return implode("\n", $out);
}

/** OpenAI tools → Kiro toolSpecification[]；为空时注入占位工具（上游不接受空数组） */
function kiro_tools(array $body): array
{
    $out = [];
    foreach (is_array($body['tools'] ?? null) ? $body['tools'] : [] as $t) {
        $fn = is_array($t) ? ($t['function'] ?? null) : null;
        if (!is_array($fn)) {
            continue;
        }
        $name = trim((string)($fn['name'] ?? ''));
        if ($name === '') {
            continue;
        }
        if (strlen($name) > 64) {
            $name = substr($name, 0, 55) . '_' . substr(sha1($name), 0, 8);
        }
        $schema = is_array($fn['parameters'] ?? null) ? $fn['parameters'] : ['type' => 'object', 'properties' => (object)[]];
        $out[] = ['toolSpecification' => [
            'name'        => $name,
            'description' => trim((string)($fn['description'] ?? '')) !== '' ? (string)$fn['description'] : ('Tool: ' . $name),
            'inputSchema' => ['json' => $schema],
        ]];
    }
    if (count($out) > 0) {
        return $out;
    }
    return [['toolSpecification' => [
        'name'        => 'no_tool_available',
        'description' => 'Placeholder: this environment exposes no tools. Never call it.',
        'inputSchema' => ['json' => ['type' => 'object', 'properties' => (object)[]]],
    ]]];
}

/**
 * 把 OpenAI messages 拆成 Kiro history + currentMessage。
 * Kiro 要求 user/assistant 交替，连续同角色合并到上一条。
 * @return array{history:array,current:string}
 */
function kiro_split_messages(array $messages, string $model): array
{
    $turns = [];
    $system = [];
    foreach ($messages as $m) {
        if (!is_array($m)) {
            continue;
        }
        $role = (string)($m['role'] ?? 'user');
        $text = kiro_text($m['content'] ?? '');
        if ($role === 'system' || $role === 'developer') {
            if ($text !== '') {
                $system[] = $text;
            }
            continue;
        }
        if ($role !== 'user' && $role !== 'assistant') {
            $role = 'user';
        }
        if ($text === '') {
            $text = '(empty placeholder)';
        }
        $last = count($turns) - 1;
        if ($last >= 0 && $turns[$last]['role'] === $role) {
            $turns[$last]['content'] .= "\n\n" . $text;
        } else {
            $turns[] = ['role' => $role, 'content' => $text];
        }
    }
    $sys = implode("\n\n", $system);
    if ($sys !== '') {
        if (count($turns) > 0 && $turns[0]['role'] === 'user') {
            $turns[0]['content'] = $sys . "\n\n" . $turns[0]['content'];
        } else {
            array_unshift($turns, ['role' => 'user', 'content' => $sys]);
        }
    }
    $current = '(empty placeholder)';
    if (count($turns) > 0 && $turns[count($turns) - 1]['role'] === 'user') {
        $current = (string)array_pop($turns)['content'];
    }
    $history = [];
    foreach ($turns as $t) {
        if ($t['role'] === 'assistant') {
            $history[] = ['assistantResponseMessage' => ['content' => (string)$t['content']]];
            continue;
        }
        $history[] = ['userInputMessage' => [
            'content'  => (string)$t['content'],
            'modelId'  => $model,
            'origin'   => 'AI_EDITOR',
        ]];
    }
    return ['history' => $history, 'current' => $current];
}

