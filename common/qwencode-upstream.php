<?php
/**
 * Qwen Code 对话上游：请求构造（protocol=qwen-code 专用）
 *
 * 上游是**标准 OpenAI 兼容**接口（dashscope compatible-mode），请求体可直接透传，
 * 本文件只做三件事：补 Bearer 头、补官方 CLI 身份头、按 stream 标记回填。
 *
 * 官方客户端头（Qwen Code 0.27.0 DefaultOpenAICompatibleProvider.buildHeaders 实测）：
 *   User-Agent / X-DashScope-UserAgent  → QwenCode/<版本> (平台; 架构)
 *   X-DashScope-CacheControl            → enable
 *   X-DashScope-AuthType                → qwen-oauth
 *
 * 关联：common/qwencode-token.php（凭据/续期）、common/qwencode-auth.php（常量）
 */
declare(strict_types=1);

require_once __DIR__ . '/qwencode-token.php';

/** 官方 CLI 身份 UA（上游按它识别客户端；缺了会更容易被限流/风控） */
function qwen_user_agent(): string
{
    return 'QwenCode/' . QWEN_CLIENT_VERSION . ' (' . strtolower(PHP_OS_FAMILY) . '; x64)';
}

/**
 * 凭据 → 推理地址：优先用后台配置的 base_url（完整含 /chat/completions），
 * 未配置时按官方规则用 resourceUrl + /v1（缺省 dashscope）。
 */
function qwen_endpoint(array $source, array $cred): string
{
    $base = rtrim(trim((string)($source['base_url'] ?? '')), '/');
    if ($base !== '') {
        return $base;
    }
    $resource = rtrim(trim((string)($cred['resourceUrl'] ?? '')), '/');
    if ($resource !== '') {
        if (!preg_match('#^https?://#i', $resource)) {
            $resource = 'https://' . $resource;
        }
        $base = substr($resource, -3) === '/v1' ? $resource : $resource . '/v1';
        return $base . QWEN_CHAT_PATH;
    }
    return qwen_default_chat_url();
}

/**
 * 上游请求头（不含源自定义头，由 merge_extra_headers 统一追加）。
 * @return array<int,string>
 */
function qwen_upstream_headers(array $cred, bool $stream): array
{
    $ua = qwen_user_agent();
    return [
        'Authorization: Bearer ' . (string)($cred['accessToken'] ?? ''),
        'Content-Type: application/json',
        'Accept: ' . ($stream ? 'text/event-stream' : 'application/json'),
        'Cache-Control: no-cache',
        'Accept-Encoding: identity',
        'User-Agent: ' . $ua,
        'X-DashScope-CacheControl: enable',
        'X-DashScope-UserAgent: ' . $ua,
        'X-DashScope-AuthType: qwen-oauth',
    ];
}

/**
 * 请求体透传：只按调用方语义对齐 stream 标记，其余字段（tools/temperature/…）原样保留。
 */
function qwen_prepare_body(array $body, bool $stream): array
{
    if ($stream) {
        $body['stream'] = true;
        // 官方 CLI 流式请求默认要 usage（OpenAI 兼容字段），保留调用方设置
    } elseif (isset($body['stream'])) {
        $body['stream'] = false;
    }
    return $body;
}

/**
 * 构造 Qwen Code 对话请求。
 *
 * @return array{url:string,headers:array<int,string>,payload:string}
 * @throws RuntimeException 模型名缺失 / 凭据缺失
 */
function qwen_build_request(array $source, array $cred, array $body, bool $stream): array
{
    $token = trim((string)($cred['accessToken'] ?? ''));
    if ($token === '') {
        throw new RuntimeException('Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录');
    }
    $model = trim((string)($body['model'] ?? ''));
    if ($model === '') {
        throw new RuntimeException('缺少模型名');
    }
    return [
        'url'     => qwen_endpoint($source, $cred),
        'headers' => qwen_upstream_headers($cred, $stream),
        'payload' => (string)json_encode(
            qwen_prepare_body($body, $stream),
            JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES
        ),
    ];
}
