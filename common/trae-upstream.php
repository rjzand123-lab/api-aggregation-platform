<?php
/**
 * Trae 对话上游：请求构造（protocol=trae 专用）
 *
 * 上游是 Trae 客户端私有协议，不是 OpenAI /chat/completions：
 *   POST {gateway}/api/agent/v3/llm_utils_chat
 *   Authorization: Cloud-IDE-JWT <token>  +  x-ide-token: <token>
 *   请求体 {app_id, app_version_code, function, model_name, messages, stream:true, ...}
 * 响应恒为 HTTP 200 + SSE 事件流（event: output / token_usage / error / done），
 * 解析见 common/trae-stream.php。
 *
 * 关键坑（来自 DSH 插件实测，逐条照抄）：
 *   - 带 tools 时模型才走结构化 tool_calls；不带会自造 <|FunctionCallBegin|> 标记
 *   - custom_model.config_source 必须是数字 1（字符串会被静默降级）
 *   - 上游 error 事件可能只发一半就断流，必须由 stream 层补可见提示
 *
 * 关联：common/trae-auth.php、common/trae-stream.php、common/proxy-upstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-auth.php';

/** 推理端点（gateway 来自凭据，经主机白名单校验） */
function trae_chat_endpoint(array $cred): string
{
    $g = rtrim(trim((string)($cred['gateway'] ?? '')), '/');
    if (!trae_gateway_allowed($g)) {
        throw new RuntimeException('Trae 凭据里的 gateway 不是官方域名，已拒绝（安全策略）');
    }
    return $g . '/api/agent/v3/llm_utils_chat';
}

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
            if (!$hasContent) {
                $m['content'] = '';
            }
            unset($m['reasoning_content']); // 上游不认这个字段
        }
        $out[] = $m;
    }
    return $out;
}

/**
 * 构造 Trae 请求。
 * @return array{url:string,headers:array<int,string>,payload:string}
 * @throws RuntimeException 凭据/模型缺失
 */
function trae_build_request(array $source, array $cred, array $body, bool $stream): array
{
    $err = trae_credential_error($cred);
    if ($err !== '') {
        throw new RuntimeException($err);
    }
    $model = trim((string)($body['model'] ?? ''));
    if ($model === '') {
        throw new RuntimeException('缺少模型名');
    }
    $payload = [
        'app_id'           => (string)($cred['appId'] ?? ''),
        'app_version_code' => (int)($cred['appVersionCode'] ?? 1238630385922),
        'function'         => trim((string)($cred['function'] ?? 'solo_agent')),
        'model_name'       => $model,
        'messages'         => trae_messages(is_array($body['messages'] ?? null) ? $body['messages'] : []),
        'stream'           => true, // 上游恒为 SSE，非流式由 stream 层聚合
    ];
    if (isset($body['max_tokens']) && (int)$body['max_tokens'] > 0) {
        $payload['max_tokens'] = (int)$body['max_tokens'];
    }
    if (!empty($body['tools']) && is_array($body['tools'])) {
        $payload['tools'] = $body['tools'];
        if (isset($body['tool_choice']) && is_string($body['tool_choice']) && $body['tool_choice'] !== '') {
            $payload['tool_choice'] = $body['tool_choice'];
        }
    }
    // 思考档位：挂在 custom_model 里，config_source 必须是数字 1
    $effort = $body['reasoning_effort'] ?? ($body['reasoning'] ?? null);
    if (is_array($effort)) {
        $effort = null; // Trae 不认对象形态
    }
    if ($effort !== null && $effort !== '') {
        $payload['custom_model'] = [
            'provider'                     => '',
            'is_preset'                    => true,
            'config_name'                  => $model,
            'config_source'                => 1,
            'model_name'                   => $model,
            'display_model_name'           => $model,
            'use_remote_service'           => true,
            'multimodal'                   => false,
            'reasoning_effort_level'       => (string)$effort,
            'prompt_max_tokens'            => null,
            'toolcall_history_max_tokens' => null,
            'extra_config'                 => null,
            'persist_meta'                 => null,
        ];
    }
    $token = (string)($cred['token'] ?? '');
    return [
        'url'     => trae_chat_endpoint($cred),
        'headers' => [
            'Content-Type: application/json',
            'Authorization: Cloud-IDE-JWT ' . $token,
            'x-ide-token: ' . $token,
            'Accept: text/event-stream',
        ],
        'payload' => (string)json_encode($payload, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES),
    ];
}
