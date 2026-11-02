<?php
/**
 * 上游请求成形与响应归一：按源的 protocol 决定请求头/请求体，回程统一成 chat 形状
 * （主干、token 统计、日志因此完全不感知上游协议）
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/anthropic.php';
// WorkBuddy 相关文件不在此处顶层加载：本文件是所有渠道请求的必经之路，
// 顶层 require 一旦因部署问题（权限位/文件缺失/语法错）失败，会把 OpenAI、
// Anthropic 渠道一起拖成 500（2026-11-02 就因新文件权限 600 全站 500 过一次）。
// 改为只在 protocol=workbuddy 的分支里按需加载，把故障爆炸半径限制在该渠道内。

/** 合并源自定义请求头；过滤含 CR/LF 的键值，防请求头注入 */
function merge_extra_headers(array $headers, string $extraJson): array
{
    $extra = json_decode($extraJson, true);
    if (!is_array($extra)) {
        return $headers;
    }
    foreach ($extra as $k => $v) {
        $k = (string)$k;
        $v = (string)$v;
        if ($k === '' || strpbrk($k, "\r\n") !== false || strpbrk($v, "\r\n") !== false) {
            continue;
        }
        $headers[] = $k . ': ' . $v;
    }
    return $headers;
}

/** 该源的上游是否 WorkBuddy 私有方言（OpenAI chat 形状 + 专用身份头） */
function upstream_is_workbuddy(array $source): bool
{
    return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'workbuddy';
}

/**
 * 组装上游请求（URL = base_url 原样，与后台「上游完整URL(含路径)」的语义一致）。
 * @return array{url:string, headers:array, payload:string}
 */
function upstream_build_request(array $source, string $upstreamKey, array $body, bool $stream): array
{
    $url = rtrim((string)$source['base_url'], '/');
    if (upstream_is_anthropic($source)) {
        $anth = chat_request_to_anthropic($body);
        if ($stream) {
            $anth['stream'] = true;
        }
        $headers = anthropic_upstream_headers($upstreamKey);
        $payload = $anth;
    } elseif (upstream_is_workbuddy($source)) {
        // WorkBuddy：OpenAI 方言 + 官方客户端身份头 + token 生命周期管理。
        // 凭据里带 refreshToken 时会顺带续期并回写 source_keys（见 workbuddy-auth.php）。
        // 按需加载（原因见文件顶部注释），故障只影响本渠道。
        require_once __DIR__ . '/workbuddy-upstream.php';
        require_once __DIR__ . '/workbuddy-auth.php';
        $cred = workbuddy_resolve_credential($upstreamKey, (int)($source['_key_id'] ?? 0));
        $headers = workbuddy_upstream_headers($cred ?? [], $upstreamKey);
        // 传入凭据 domain：国际版网关要求首条消息为 system（见 workbuddy_prepare_body）
        $payload = workbuddy_prepare_body($body, (string)($cred['domain'] ?? ''));
    } else {
        $headers = [
            'Content-Type: application/json',
            'Authorization: Bearer ' . $upstreamKey,
            'User-Agent: api-gateway/1.0',
        ];
        $payload = $body;
    }
    $headers = merge_extra_headers($headers, (string)($source['extra_headers'] ?? ''));
    return [
        'url'     => $url,
        'headers' => $headers,
        'payload' => (string)json_encode($payload, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES),
    ];
}

/** 上游非流式响应归一为 chat 形状 JSON 字符串（OpenAI 源原样返回） */
function upstream_response_to_chat(array $source, string $raw): string
{
    return upstream_is_anthropic($source) ? anthropic_body_to_chat($raw) : $raw;
}
