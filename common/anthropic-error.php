<?php
/**
 * 错误响应按客户端协议成形：Anthropic 客户端必须收到 {type:'error',error:{...}}，
 * 否则 Claude Code 一类工具会把错误显示成 "API Error"。
 */
declare(strict_types=1);

require_once __DIR__ . '/functions.php';

/** 当前请求是否为 Anthropic 协议客户端（传参设置，不传参读取） */
function anthropic_client_mode(?bool $set = null): bool
{
    static $on = false;
    if ($set !== null) {
        $on = $set;
    }
    return $on;
}

/** HTTP 状态码 / OpenAI 错误类型 → Anthropic 错误类型 */
function anthropic_error_type(string $type, int $code): string
{
    return match (true) {
        $code === 401 => 'authentication_error',
        $code === 403 => 'permission_error',
        $code === 404 => 'not_found_error',
        $code === 429 => 'rate_limit_error',
        $code >= 500  => 'api_error',
        default       => 'invalid_request_error',
    };
}

/** 输出 Anthropic 形状错误 JSON 并结束 */
function anthropic_api_error(string $message, int $code = 400, string $type = 'invalid_request_error'): never
{
    json_out([
        'type'  => 'error',
        'error' => ['type' => anthropic_error_type($type, $code), 'message' => $message],
    ], $code);
}

/** 按客户端协议输出错误 JSON 并结束（chat/responses 客户端走原 api_error） */
function client_api_error(string $message, int $code = 400, string $type = 'invalid_request_error'): never
{
    if (anthropic_client_mode()) {
        anthropic_api_error($message, $code, $type);
    }
    api_error($message, $code, $type);
}

/**
 * 上游失败时按客户端协议成形错误体。
 * $raw 是已归一为 chat 形状的上游错误 JSON（可能为空/非 JSON）。
 */
function client_upstream_error(string $raw, string $fallback, int $code): array
{
    $j = json_decode($raw, true);
    $msg = is_array($j) ? trim((string)($j['error']['message'] ?? '')) : '';
    if ($msg === '') {
        $msg = $fallback;
    }
    $type = is_array($j) ? (string)($j['error']['type'] ?? 'upstream_error') : 'upstream_error';
    if (anthropic_client_mode()) {
        return ['type' => 'error', 'error' => ['type' => anthropic_error_type($type, $code), 'message' => $msg]];
    }
    return ['error' => ['message' => $msg, 'type' => $type === '' ? 'upstream_error' : $type, 'code' => $code]];
}
