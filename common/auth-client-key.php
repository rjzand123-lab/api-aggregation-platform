<?php
/**
 * 客户端密钥提取：兼容 OpenAI 与 Anthropic 两种携带方式
 * （Claude Code 等官方客户端只发 x-api-key + anthropic-version，不会带 Bearer）
 */
declare(strict_types=1);

/** 取出请求里携带的客户端密钥明文；无密钥返回空串 */
function client_key_candidate(): string
{
    $auth = $_SERVER['HTTP_AUTHORIZATION'] ?? '';
    if ($auth === '' && isset($_SERVER['REDIRECT_HTTP_AUTHORIZATION'])) {
        $auth = (string)$_SERVER['REDIRECT_HTTP_AUTHORIZATION'];
    }
    if (preg_match('/^Bearer\s+(.+)$/i', $auth, $m)) {
        return trim($m[1]);
    }
    return trim((string)($_SERVER['HTTP_X_API_KEY'] ?? ''));
}
