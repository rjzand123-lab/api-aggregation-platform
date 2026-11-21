<?php
/**
 * 上游 400 InvalidParameter 时的消息兼容清洗。
 *
 * 背景：AI 工具会把 assistant 的 `reasoning_content`、`content: null` 原样回传；
 * 部分 OpenAI 兼容上游（如日日新 SenseNova）对 null content 或未知字段直接 400
 * `inference request is invalid / InvalidParameter`。这里只在「首次 400 且错误码像参数问题」
 * 时做一次兜底重试，不动正常请求，避免影响依赖 reasoning_content 回传的上游（如 Kimi 思考模型）。
 */
declare(strict_types=1);

/** 上游错误体是否属于「请求参数不合法」类（可尝试清洗后重试） */
function upstream_invalid_param(?string $body): bool
{
    if ($body === null || $body === '') {
        return false;
    }
    $b = strtolower($body);
    // 'invalid_parameter'：上游（如魔塔）返回 invalid_parameter_error，旧列表只有带空格/无分隔两种写法，
    // 下划线形态漏匹配 → 该触发的清洗重试从未执行（实测 10 次 400 全部卡在这里）。
    foreach (['invalidparameter', 'invalid_parameter', 'invalid_request', 'invalid request', 'invalid parameter', 'invalid params'] as $needle) {
        if (str_contains($b, $needle)) {
            return true;
        }
    }
    return false;
}

/**
 * 清洗 chat 请求体里的消息：去掉输出侧字段 reasoning_content、把 assistant 的 null content 改成空串、
 * 丢弃既无 content 又无 tool_calls 的空 assistant 消息、把不被识别的 developer 角色降级为 system。
 * 返回清洗后的 body；没有变化时原样返回（可用 === 判断是否需要重试）。
 *
 * 注意：developer→system 只在「首次 400 后兜底重试」时生效，正常请求里 developer 会原样透传给
 * 支持它的上游，避免损失语义。
 */
function sanitize_chat_messages(array $body): array
{
    if (!isset($body['messages']) || !is_array($body['messages'])) {
        return $body;
    }
    $out = [];
    foreach ($body['messages'] as $m) {
        if (!is_array($m)) {
            $out[] = $m;
            continue;
        }
        unset($m['reasoning_content']);
        $role = (string)($m['role'] ?? '');
        // 不支持 developer 角色的上游（Kimi、通义、SenseNova 等）会 400，这里降级为语义等价的 system。
        if ($role === 'developer') {
            $m['role'] = 'system';
            $role = 'system';
        }
        if ($role === 'assistant') {
            $hasTools = !empty($m['tool_calls']);
            if (($m['content'] ?? null) === null) {
                if (!$hasTools) {
                    continue; // 空 assistant 消息直接丢弃
                }
                $m['content'] = '';
            }
        }
        $out[] = $m;
    }
    $body['messages'] = $out;
    return $body;
}
