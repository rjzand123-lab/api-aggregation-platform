<?php
/**
 * Trae 消息转换：OpenAI chat messages → Trae 私有协议 messages。
 *
 * 从 common/trae-upstream.php 拆出（原文件超 200 行硬上限）；
 * 本文件只做「消息形状」转换，不涉及 URL/鉴权/请求体装配。
 *
 * 三处上游硬性要求（踩过坑，见 wiki/memory）：
 *   - assistant.tool_calls 内字段名必须是 function_call（OpenAI 的 function 会让上游报
 *     `ToolCall read field 4 'FunctionCall' error: required field Name is not set`）；
 *   - messages[].content 必须是内容块数组，字符串会被 400
 *     （cannot unmarshal string into ... LLMRawMessageContent）；
 *   - assistant 的 reasoning_content 上游不认，须剔除。
 *
 * 关联：common/trae-upstream.php（trae_build_request 调用）、common/trae-trim.php（先裁剪再转换）。
 */
declare(strict_types=1);

/**
 * OpenAI chat 消息 → Trae messages。
 * 原样透传（Trae 接受 OpenAI 形状），只做两处兜底清洗：
 *   - assistant 的 null content 改空串
 *   - 丢掉既无 content 又无 tool_calls 的空 assistant（避免上游 400）
 */
function trae_messages(array $messages): array
{
    $out = [];
    foreach ($messages as $m) {
        if (!is_array($m)) {
            continue;
        }
        $role = (string)($m['role'] ?? '');
        if ($role === 'assistant') {
            $hasContent = isset($m['content']) && $m['content'] !== null && $m['content'] !== '';
            $hasTools = !empty($m['tool_calls']);
            if (!$hasContent && !$hasTools) {
                continue;
            }
            unset($m['reasoning_content']); // 上游不认这个字段
        }
        // Trae 的工具调用字段叫 function_call（OpenAI 叫 function）；原样发会让上游
        // 报 `ToolCall read field 4 'FunctionCall' error: required field Name is not set`。
        if (!empty($m['tool_calls']) && is_array($m['tool_calls'])) {
            $calls = [];
            foreach ($m['tool_calls'] as $c) {
                if (!is_array($c)) {
                    continue;
                }
                $fn = is_array($c['function'] ?? null) ? $c['function']
                    : (is_array($c['function_call'] ?? null) ? $c['function_call'] : null);
                if ($fn === null) {
                    continue;
                }
                $call = $c;
                unset($call['function'], $call['function_call']);
                $call['function_call'] = [
                    'name'      => (string)($fn['name'] ?? ''),
                    'arguments' => (string)($fn['arguments'] ?? ''),
                ];
                $calls[] = $call;
            }
            $m['tool_calls'] = $calls;
        }
        // Trae 的 content 必须是「内容块数组」：直接发字符串会被上游 400
        // （bad request: cannot unmarshal string into ... content of type []*LLMRawMessageContent）。
        // OpenAI 客户端普遍发字符串，这里统一转成 [{type:"text",text:"..."}]。
        $content = $m['content'] ?? '';
        if (is_string($content)) {
            $m['content'] = $content === '' ? [] : [['type' => 'text', 'text' => $content]];
        } elseif (is_array($content)) {
            $parts = [];
            foreach ($content as $p) {
                if (is_string($p)) {
                    $parts[] = ['type' => 'text', 'text' => $p];
                } elseif (is_array($p)) {
                    $parts[] = $p;
                }
            }
            $m['content'] = $parts;
        }
        $out[] = $m;
    }
    return $out;
}
