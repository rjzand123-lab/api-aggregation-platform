<?php
/**
 * Gemini Code Assist 响应语义 → OpenAI chat 形状（protocol=gemini-cli 专用）
 *
 * Code Assist 的响应统一包一层：`{"response":{candidates,usageMetadata,...}}`
 * （非流式 generateContent 与流式 streamGenerateContent 都是）。
 *
 * 映射照抄参考实现 GeminiConverter.toOpenAIResponse / toOpenAIStreamChunk：
 *   parts[].text（thought=true → reasoning_content，否则 content）
 *   parts[].functionCall → tool_calls（args 对象序列化成 arguments 字符串）
 *   finishReason: STOP→stop / MAX_TOKENS→length / SAFETY 等→content_filter /
 *                 有工具调用且 stop→tool_calls
 *   usageMetadata: promptTokenCount / candidatesTokenCount / totalTokenCount /
 *                  cachedContentTokenCount / thoughtsTokenCount
 *
 * 本文件放「响应语义」（信封拆解/usage/finish/delta + 非流式聚合）；
 * SSE 逐帧解析在 common/geminicli-stream.php。
 *
 * 关联：common/geminicli-stream.php、common/proxy-upstream.php（非流式聚合）、
 *       common/geminicli-upstream.php
 */
declare(strict_types=1);

/** Gemini finishReason → OpenAI finish_reason（未列出的按 stop 兜底） */
function geminicli_finish_reason(?string $fr, bool $sawTool): ?string
{
    if ($fr === null || $fr === '') {
        return null;
    }
    $map = [
        'FINISH_REASON_UNSPECIFIED' => 'stop',
        'STOP'                      => 'stop',
        'MAX_TOKENS'                => 'length',
        'SAFETY'                    => 'content_filter',
        'RECITATION'                => 'content_filter',
        'BLOCKLIST'                 => 'content_filter',
        'PROHIBITED_CONTENT'        => 'content_filter',
        'SPII'                      => 'content_filter',
        'MODEL_ARMOR'               => 'content_filter',
        'MALFORMED_FUNCTION_CALL'   => 'stop',
        'OTHER'                     => 'stop',
    ];
    $out = $map[$fr] ?? 'stop';
    if ($out === 'stop' && $sawTool) {
        $out = 'tool_calls';
    }
    return $out;
}

/** 去掉 Code Assist 的 response 信封；无信封但本身是 Gemini 响应时原样返回 */
function geminicli_unwrap(array $j): ?array
{
    if (is_array($j['response'] ?? null)) {
        return $j['response'];
    }
    if (isset($j['candidates']) || isset($j['usageMetadata']) || isset($j['promptFeedback'])) {
        return $j;
    }
    return null;
}

/** usageMetadata → OpenAI usage（缺字段补 0，与参考实现一致） */
function geminicli_usage(?array $meta): ?array
{
    if ($meta === null) {
        return null;
    }
    $prompt = (int)($meta['promptTokenCount'] ?? 0);
    $out    = (int)($meta['candidatesTokenCount'] ?? 0);
    $cached = (int)($meta['cachedContentTokenCount'] ?? 0);
    return [
        'prompt_tokens'             => $prompt,
        'completion_tokens'         => $out,
        'total_tokens'              => (int)($meta['totalTokenCount'] ?? ($prompt + $out)),
        'prompt_tokens_details'     => ['cached_tokens' => $cached],
        'completion_tokens_details' => ['reasoning_tokens' => (int)($meta['thoughtsTokenCount'] ?? 0)],
    ];
}

/**
 * 一个 functionCall → OpenAI tool_calls 增量项（序号取自 $st，跨 chunk 连续）。
 * @return array<string,mixed>
 */
function geminicli_tool_delta(array $fc, array &$st): array
{
    $args = $fc['args'] ?? new stdClass();
    $id = trim((string)($fc['id'] ?? ''));
    return [
        'index'    => $st['toolIndex']++,
        'id'       => $id !== '' ? $id : 'call_' . bin2hex(random_bytes(6)),
        'type'     => 'function',
        'function' => [
            'name'      => (string)($fc['name'] ?? ''),
            'arguments' => is_string($args) ? $args
                : (string)json_encode($args, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES),
        ],
    ];
}

/**
 * 一份 Gemini 响应（已拆信封）→ delta / finish_reason。
 * 工具调用序号跨 chunk 累加（OpenAI 客户端按 index 合并增量），存于 $st。
 * @return array{delta:array,finish:?string,hasPart:bool}
 */
function geminicli_delta_from_response(array $resp, array &$st): array
{
    $cand = is_array($resp['candidates'][0] ?? null) ? $resp['candidates'][0] : [];
    $content = '';
    $reasoning = '';
    $tools = [];
    $hasPart = false;
    $parts = is_array($cand['content']['parts'] ?? null) ? $cand['content']['parts'] : [];
    foreach ($parts as $p) {
        if (!is_array($p)) {
            continue;
        }
        if (array_key_exists('text', $p)) {
            $hasPart = true;
            if (!empty($p['thought'])) {
                $reasoning .= (string)$p['text'];
            } else {
                $content .= (string)$p['text'];
            }
        }
        if (is_array($p['functionCall'] ?? null)) {
            $hasPart = true;
            $tools[] = geminicli_tool_delta($p['functionCall'], $st);
        }
        // Gemini 3 会先回只带 thoughtSignature 的 part；记为「收到过内容」，避免整段流被判空
        if (isset($p['thoughtSignature']) || isset($p['thought_signature'])) {
            $hasPart = true;
        }
    }
    if (count($tools) > 0) {
        $st['sawTool'] = true;
    }
    $finish = geminicli_finish_reason($cand['finishReason'] ?? null, (bool)$st['sawTool']);
    $delta = [];
    if ($content !== '') {
        $delta['content'] = $content;
    }
    if ($reasoning !== '') {
        $delta['reasoning_content'] = $reasoning;
    }
    if (count($tools) > 0) {
        $delta['tool_calls'] = $tools;
    }
    return ['delta' => $delta, 'finish' => $finish, 'hasPart' => $hasPart];
}


/** 非流式：Code Assist 响应体 → chat.completion JSON 字符串 */
function geminicli_completion_from_json(string $raw, string $model = ''): string
{
    $j = json_decode($raw, true);
    if (!is_array($j) || isset($j['error'])) {
        return $raw; // 错误体原样上交，由上层收敛文案
    }
    $resp = geminicli_unwrap($j);
    if ($resp === null || !is_array($resp['candidates'] ?? null) || count($resp['candidates']) === 0) {
        return $raw;
    }
    $st = ['id' => 'chatcmpl-' . bin2hex(random_bytes(8)), 'created' => time(), 'model' => $model, 'toolIndex' => 0, 'sawTool' => false];
    $d = geminicli_delta_from_response($resp, $st);
    $message = ['role' => 'assistant', 'content' => (string)($d['delta']['content'] ?? '')];
    if (isset($d['delta']['reasoning_content'])) {
        $message['reasoning_content'] = $d['delta']['reasoning_content'];
    }
    if (isset($d['delta']['tool_calls'])) {
        $calls = [];
        foreach ($d['delta']['tool_calls'] as $tc) {
            unset($tc['index']);
            $calls[] = $tc;
        }
        $message['tool_calls'] = $calls;
    }
    $obj = [
        'id'      => $st['id'],
        'object'  => 'chat.completion',
        'created' => $st['created'],
        'model'   => $model,
        'choices' => [[
            'index'         => 0,
            'message'       => $message,
            'finish_reason' => $d['finish'] ?? ($st['sawTool'] ? 'tool_calls' : 'stop'),
        ]],
    ];
    $usage = geminicli_usage(is_array($resp['usageMetadata'] ?? null) ? $resp['usageMetadata'] : null);
    if ($usage !== null) {
        $obj['usage'] = $usage;
    }
    return (string)json_encode($obj, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}
