<?php
/**
 * OpenAI chat messages → Gemini 原生 contents（protocol=gemini-cli 专用）
 *
 * 转换规则照抄参考实现 justlovemaki/AIClient2API（src/converters/strategies/
 * OpenAIConverter.js 的 toGeminiRequest 分支）：
 *   system/developer → systemInstruction.parts[].text
 *   user            → {role:'user', parts:[{text} | {inlineData:{mimeType,data}}]}
 *   assistant       → {role:'model', parts:[{text} | {functionCall:{name,args,id}}]}
 *   tool            → {role:'user', parts:[{functionResponse:{name,response:{result}}}]}
 *
 * 工具声明（tools[].functionDeclarations[]）与 JSON Schema 清洗在
 * common/geminicli-tools.php（Gemini 只认 7 个 schema 关键字，拆开更清楚）。
 *
 * 已知边界：只接受 data: 形式的图片（inlineData），http(s) 图片 URL 不下发
 * （上游要求内联字节，抓取外链属于另一件事，不在本文件职责内）。
 *
 * 关联：common/geminicli-tools.php、common/geminicli-upstream.php、
 *       common/geminicli-response.php
 */
declare(strict_types=1);

/**
 * 单条 content（字符串或 OpenAI 多模态数组）→ Gemini parts。
 * @return array<int,array<string,mixed>>
 */
function geminicli_content_parts(mixed $content): array
{
    if (is_string($content)) {
        return $content === '' ? [] : [['text' => $content]];
    }
    if (!is_array($content)) {
        return [];
    }
    $parts = [];
    foreach ($content as $item) {
        if (!is_array($item)) {
            continue;
        }
        $type = (string)($item['type'] ?? '');
        if (($type === 'text' || $type === 'input_text') && isset($item['text'])) {
            $txt = (string)$item['text'];
            if ($txt !== '') {
                $parts[] = ['text' => $txt];
            }
            continue;
        }
        if ($type !== 'image_url' && $type !== 'input_image') {
            continue;
        }
        $url = $item['image_url']['url'] ?? $item['image_url'] ?? $item['url'] ?? '';
        $url = is_array($url) ? (string)($url['url'] ?? '') : (string)$url;
        if (strncmp($url, 'data:', 5) !== 0) {
            continue; // 外链图片不支持内联（见文件头注释）
        }
        $comma = strpos($url, ',');
        $header = $comma !== false ? substr($url, 5, $comma - 5) : '';
        $semi = strpos($header, ';');
        $mime = $semi !== false ? substr($header, 0, $semi) : '';
        if ($comma === false || $mime === '') {
            continue;
        }
        $parts[] = ['inlineData' => ['mimeType' => $mime, 'data' => substr($url, $comma + 1)]];
    }
    return $parts;
}

/** assistant 的 tool_calls → functionCall parts（Gemini 侧 args 是对象，不是字符串） */
function geminicli_tool_call_parts(array $msg, array &$names): array
{
    $calls = $msg['tool_calls'] ?? null;
    if (!is_array($calls)) {
        return [];
    }
    $parts = [];
    foreach ($calls as $tc) {
        if (!is_array($tc) || (string)($tc['type'] ?? 'function') !== 'function') {
            continue;
        }
        $fn = is_array($tc['function'] ?? null) ? $tc['function'] : [];
        $name = trim((string)($fn['name'] ?? ''));
        if ($name === '') {
            continue;
        }
        $args = $fn['arguments'] ?? [];
        if (is_string($args)) {
            $decoded = json_decode($args, true);
            $args = is_array($decoded) ? $decoded : new stdClass();
        }
        $id = trim((string)($tc['id'] ?? ''));
        $call = ['name' => $name, 'args' => is_array($args) ? $args : new stdClass()];
        if ($id !== '') {
            $call['id'] = $id;
            $names[$id] = $name;
        }
        $parts[] = ['functionCall' => $call];
    }
    return $parts;
}

/** tool 角色消息 → functionResponse parts（名字靠前面 assistant 的 tool_calls 回填） */
function geminicli_tool_result_parts(array $msg, array $names): array
{
    $id = trim((string)($msg['tool_call_id'] ?? ''));
    $name = $id !== '' && isset($names[$id]) ? (string)$names[$id] : trim((string)($msg['name'] ?? ''));
    if ($name === '') {
        $name = 'tool';
    }
    $content = $msg['content'] ?? '';
    if (!is_string($content)) {
        $content = (string)json_encode($content, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    }
    $resp = ['result' => $content];
    return [['functionResponse' => ['name' => $name, 'response' => $resp]]];
}

/**
 * 整段 messages → {contents, systemInstruction}。
 * 连续同角色合并成一条 content（Gemini 对交替轮次更友好）。
 *
 * @return array{contents:array,systemInstruction:?array}
 */
function geminicli_messages_to_contents(array $messages): array
{
    $contents = [];
    $sysParts = [];
    $names = [];
    foreach ($messages as $msg) {
        if (!is_array($msg)) {
            continue;
        }
        $role = strtolower(trim((string)($msg['role'] ?? 'user')));
        if ($role === 'system' || $role === 'developer') {
            $sysParts = array_merge($sysParts, geminicli_content_parts($msg['content'] ?? ''));
            continue;
        }
        if ($role === 'tool' || $role === 'function') {
            $parts = geminicli_tool_result_parts($msg, $names);
            $gRole = 'user';
        } elseif ($role === 'assistant' || $role === 'model') {
            $parts = array_merge(
                geminicli_content_parts($msg['content'] ?? ''),
                geminicli_tool_call_parts($msg, $names)
            );
            $gRole = 'model';
        } else {
            $parts = geminicli_content_parts($msg['content'] ?? '');
            $gRole = 'user';
        }
        if (count($parts) === 0) {
            continue;
        }
        $last = count($contents) - 1;
        if ($last >= 0 && $contents[$last]['role'] === $gRole) {
            $contents[$last]['parts'] = array_merge($contents[$last]['parts'], $parts);
            continue;
        }
        $contents[] = ['role' => $gRole, 'parts' => $parts];
    }
    return [
        'contents'          => $contents,
        'systemInstruction' => count($sysParts) > 0 ? ['parts' => $sysParts] : null,
    ];
}
