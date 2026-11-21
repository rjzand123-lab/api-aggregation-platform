<?php
/**
 * Kiro 对话请求构造（protocol=kiro 专用）
 *
 * 上游是私有 JSON（generateAssistantResponse），不是 OpenAI 协议：
 *   {conversationState:{chatTriggerType:"MANUAL",currentMessage:{userInputMessage:
 *     {content,modelId,origin:"AI_EDITOR",userInputMessageContext:{tools}}},history},
 *    profileArn}
 * 响应固定为 AWS Event Stream（解析见 common/kiro-eventstream.php / kiro-stream.php）。
 *
 * 请求头与 kiro-gateway 实测一致：x-amz-target + x-amzn-kiro-agent-mode + 伪装
 * aws-sdk-js UA；amz-sdk-invocation-id 每次随机。tools 不能传空数组（上游会
 * 报 "Improperly formed request"），无工具时注入 no_tool_available 占位工具。
 *
 * 关联：common/kiro-auth.php、common/kiro-token.php、common/kiro-profile.php、
 *       common/kiro-catalog.php、common/proxy-upstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/request_helpers.php';

require_once __DIR__ . '/kiro-auth.php';
require_once __DIR__ . '/kiro-messages.php';

/** 稳定机器指纹：由 clientId 派生（可复现、不泄露密钥） */
function kiro_machine_id(array $cred): string
{
    return substr(sha1('kiro-' . (string)($cred['clientId'] ?? '')), 0, 32);
}

/** 伪装成 Kiro IDE 的 aws-sdk-js UA */
function kiro_user_agent(array $cred): string
{
    $mid = kiro_machine_id($cred);
    return 'aws-sdk-js/1.0.34 ua/2.1 os/linux lang/js md/nodejs#22.19.0 '
        . 'api/codewhispererstreaming#1.0.34 m/E KiroIDE-' . KIRO_CLIENT_VERSION . '-' . $mid;
}

/** RFC 4122 v4 UUID（amz-sdk-invocation-id） */
function kiro_uuid4(): string
{
    $b = random_bytes(16);
    $b[6] = chr((ord($b[6]) & 0x0f) | 0x40);
    $b[8] = chr((ord($b[8]) & 0x3f) | 0x80);
    return vsprintf('%s%s-%s-%s-%s-%s%s%s', str_split(bin2hex($b), 4));
}

/** 模型别名：OpenAI 侧习惯用连字符，Kiro 上游用点号 */
function kiro_map_model(string $model): string
{
    $aliases = [
        'claude-sonnet-4-5' => 'claude-sonnet-4.5',
        'claude-sonnet-4-6' => 'claude-sonnet-4.6',
        'claude-haiku-4-5'  => 'claude-haiku-4.5',
        'claude-opus-4-5'   => 'claude-opus-4.5',
        'claude-opus-4-6'   => 'claude-opus-4.6',
        'claude-opus-4-7'   => 'claude-opus-4.7',
        'deepseek-v3.2'     => 'deepseek-3.2',
        'deepseek-v3-2'     => 'deepseek-3.2',
        'qwen3-coder'       => 'qwen3-coder-next',
    ];
    $m = trim($model);
    return $aliases[$m] ?? $m;
}

/** 推理地址：后台 base_url 优先；缺省走报告指明的 codewhisperer 端点（Builder ID 兼容） */
function kiro_endpoint(array $source, array $cred): string
{
    $base = trim((string)($source['base_url'] ?? ''));
    if ($base !== '') {
        return $base;
    }
    $r = preg_match('/^[a-z]{2}-[a-z]+-\d$/', (string)($cred['region'] ?? '')) === 1
        ? (string)$cred['region'] : KIRO_OIDC_REGION;
    return 'https://codewhisperer.' . $r . '.amazonaws.com/generateAssistantResponse';
}

/**
 * 构造 Kiro 请求。
 * @return array{url:string,headers:array<int,string>,payload:string}
 * @throws RuntimeException 凭据/模型/profileArn 缺失
 */
function kiro_build_request(array $source, array $cred, array $body, bool $stream): array
{
    $token = trim((string)($cred['accessToken'] ?? ''));
    $model = kiro_map_model((string)($body['model'] ?? ''));
    $profile = trim((string)($cred['profileArn'] ?? ''));
    if ($token === '') {
        throw new RuntimeException('Kiro 渠道凭据不可用：缺少 accessToken，请重新做设备码登录');
    }
    if ($model === '') {
        throw new RuntimeException('缺少模型名');
    }
    if ($profile === '') {
        throw new RuntimeException('Kiro 渠道缺少 profileArn：请重新登录，或检查 ListAvailableProfiles 是否可访问');
    }
    $split = kiro_split_messages(is_array($body['messages'] ?? null) ? $body['messages'] : [], $model);
    $payload = [
        'conversationState' => [
            'chatTriggerType' => 'MANUAL',
            'currentMessage'  => ['userInputMessage' => [
                'content'               => $split['current'],
                'modelId'               => $model,
                'origin'                => 'AI_EDITOR',
                'userInputMessageContext' => ['tools' => kiro_tools($body)],
            ]],
        ],
        'profileArn' => $profile,
    ];
    if (count($split['history']) > 0) {
        $payload['conversationState']['history'] = $split['history'];
    }
    return [
        'url'     => kiro_endpoint($source, $cred),
        'headers' => kiro_upstream_headers($cred),
        'payload' => json_encode_body($payload), // 非法 UTF-8 兜底
    ];
}

/** 上游请求头（不含源自定义头，由 merge_extra_headers 统一追加） */
function kiro_upstream_headers(array $cred): array
{
    $ua = kiro_user_agent($cred);
    return [
        'Authorization: Bearer ' . (string)($cred['accessToken'] ?? ''),
        'Content-Type: application/x-amz-json-1.0',
        'Accept: application/json',
        'x-amz-target: AmazonCodeWhispererStreamingService.GenerateAssistantResponse',
        'x-amz-user-agent: aws-sdk-js/1.0.34 KiroIDE-' . KIRO_CLIENT_VERSION . '-' . kiro_machine_id($cred),
        'x-amzn-codewhisperer-optout: true',
        'x-amzn-kiro-agent-mode: vibe',
        'amz-sdk-invocation-id: ' . kiro_uuid4(),
        'amz-sdk-request: attempt=1; max=1',
        'User-Agent: ' . $ua,
    ];
}
