<?php
/**
 * Qoder 对话上游：请求构造（protocol=qoder 专用）
 *
 * Qoder 的 /algo/api/v2/service/pro/sse/agent_chat_generation：
 *   · 请求体必须 Encode=1 编码，签名与 Bodyhash 都覆盖编码后的字节
 *   · 字段对齐官方 CLI（见 DSH 插件 buildChatBody），服务端会挑缺字段
 *
 * SSE 解析见 common/qoder-stream.php；凭据见 common/qoder-token.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/qoder-token.php';

/** 合法思考档位（上游对未知值回 400，upriver 只认这几档） */
const QODER_EFFORTS = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max'];

/** 从最后一轮 user 消息提取纯文本（chat_context.originalContent 用） */
function qoder_last_user_text(array $messages): string
{
    foreach (array_reverse($messages) as $m) {
        if (!is_array($m) || ($m['role'] ?? '') !== 'user') {
            continue;
        }
        $c = $m['content'] ?? '';
        if (is_string($c)) {
            return $c;
        }
        if (is_array($c)) {
            $parts = [];
            foreach ($c as $p) {
                if (is_array($p) && ($p['type'] ?? '') === 'text') {
                    $parts[] = (string)($p['text'] ?? '');
                }
            }
            return implode("\n", $parts);
        }
        return '';
    }
    return '';
}

/** 上游 parameters 块：思考开关 / max_tokens / temperature / 档位 */
function qoder_parameters(array $body): array
{
    $params = ['enable_thinking' => false];
    $max = (int)($body['max_tokens'] ?? $body['max_completion_tokens'] ?? 0);
    if ($max > 0) {
        $params['max_tokens'] = $max;
    }
    if (isset($body['temperature']) && is_numeric($body['temperature'])) {
        $params['temperature'] = (float)$body['temperature'];
    }
    $effort = strtolower(trim((string)($body['reasoning_effort'] ?? '')));
    if (in_array($effort, QODER_EFFORTS, true)) {
        $params['enable_thinking'] = true;
        $params['reasoning_effort'] = $effort;
    } elseif (($body['enable_thinking'] ?? null) === true) {
        $params['enable_thinking'] = true;
    }
    return $params;
}

/** 组装 chat_context 块（客户端用来展示“这轮问了什么”） */
function qoder_chat_context(string $modelKey, string $prompt, bool $reasoning): array
{
    return [
        'chatPrompt' => '',
        'imageUrls'  => null,
        'extra'      => [
            'context'         => [],
            'modelConfig'     => ['key' => $modelKey, 'is_reasoning' => $reasoning],
            'originalContent' => $prompt,
        ],
        'features'   => [],
        'text'       => $prompt,
    ];
}

/** 组装 business 块 */
function qoder_business_block(string $rid, string $prompt): array
{
    return [
        'product'  => 'cli',
        'version'  => '1.0.0',
        'type'     => 'agent',
        'stage'    => 'start',
        'id'       => $rid,
        'name'     => mb_substr($prompt, 0, 30),
        'begin_at' => (int)(microtime(true) * 1000),
    ];
}

/**
 * OpenAI chat 请求体 → Qoder agent_chat_generation 载荷。
 *
 * @param string $modelKey 目录里的 key（如 qmodel_38max）
 */
function qoder_payload(array $body, string $modelKey): array
{
    $messages = is_array($body['messages'] ?? null) ? array_values($body['messages']) : [];
    $prompt = qoder_last_user_text($messages);
    $rid = qoder_uuid4();
    $params = qoder_parameters($body);
    $payload = [
        'request_id'       => $rid,
        'request_set_id'   => $rid,
        'chat_record_id'   => $rid,
        'session_id'       => qoder_uuid4(),
        'stream'           => true,
        'chat_task'        => 'FREE_INPUT',
        'is_reply'         => true,
        'is_retry'         => false,
        'source'           => 1,
        'version'          => '3',
        'agent_id'         => 'agent_common',
        'task_id'          => 'common',
        'session_type'     => QODER_SESSION_TYPE,
        'code_language'    => '',
        'chat_prompt'      => '',
        'image_urls'       => null,
        'aliyun_user_type' => '',
        'system'           => '',
        'messages'         => $messages,
        'tools'            => is_array($body['tools'] ?? null) ? $body['tools'] : [],
        'parameters'       => $params,
        'chat_context'     => qoder_chat_context($modelKey, $prompt, $params['enable_thinking']),
        'model_config'     => ['key' => $modelKey, 'source' => 'system'],
        'business'         => qoder_business_block($rid, $prompt),
    ];
    if (isset($body['tool_choice'])) {
        $payload['tool_choice'] = $body['tool_choice'];
    }
    return $payload;
}

/**
 * 构造 Qoder 对话请求：URL 用源 base_url（缺省走官方 chat 路径）。
 *
 * @return array{url:string,headers:array<string>,payload:string}
 * @throws RuntimeException 模型名缺失或签名不可用
 */
function qoder_build_request(array $source, array $cred, array $body): array
{
    $url = trim((string)($source['base_url'] ?? ''));
    if ($url === '') {
        $url = QODER_GATEWAY . QODER_CHAT_PATH;
    }
    $model = trim((string)($body['model'] ?? ''));
    if ($model === '') {
        throw new RuntimeException('缺少模型名');
    }
    $json = (string)json_encode(qoder_payload($body, $model), JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    $encoded = qoder_encode_body($json);
    $headers = qoder_headers_list(qoder_cosy_headers($encoded, $url, $cred));
    $headers[] = 'Content-Type: application/json';
    $headers[] = 'Accept: text/event-stream';
    $headers[] = 'Cache-Control: no-cache';
    $headers[] = 'Accept-Encoding: identity';
    $headers[] = 'X-Model-Key: ' . $model;
    $headers[] = 'X-Model-Source: system';
    return ['url' => $url, 'headers' => $headers, 'payload' => $encoded];
}
