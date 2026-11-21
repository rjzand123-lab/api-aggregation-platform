<?php
/**
 * 上游请求成形与响应归一：按源的 protocol 决定请求头/请求体，回程统一成 chat 形状
 * （主干、token 统计、日志因此完全不感知上游协议）
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/anthropic.php';
// 质量诊断（reasoning_content_stripped 计数）：公共文件自带依赖，不指望调用方已加载
require_once __DIR__ . '/quality-record.php';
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

/** 该源是否为 Qoder（COSY 签名 + Encode=1 的自定义协议） */
function upstream_is_qoder(array $source): bool
{
    return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'qoder';
}

/** 该源是否为 Qwen Code（设备码 OAuth + DashScope OpenAI 兼容） */
function upstream_is_qwencode(array $source): bool
{
    return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'qwen-code';
}

/** 该源是否为 iFlow（心流，API Key 直填 + OpenAI 兼容） */
function upstream_is_iflow(array $source): bool
{
    return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'iflow';
}

/** 该源是否为 Kiro（AWS SSO OIDC + 私有 JSON + Event Stream） */
function upstream_is_kiro(array $source): bool
{
    return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'kiro';
}
/** 该源是否为 Gemini CLI（Google Code Assist 私有 JSON + SSE） */
function upstream_is_geminicli(array $source): bool { return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'gemini-cli'; }
/** 该源是否为 Trae（桌面端凭据 + 私有 agent SSE） */
function upstream_is_trae(array $source): bool { return strtolower(trim((string)($source['protocol'] ?? 'openai'))) === 'trae'; }

/**
 * 通用 OpenAI 兼容源的请求体归一。
 *
 * 仅做轻量字段清洗（assistant 的 reasoning_content / null content），
 * 不再预先把 developer 改写成 system：
 *   - 支持 developer 的上游（OpenAI 官方、DeepSeek 等）能正确接收该角色；
 *   - 不支持的上游会回 400，由 proxy-retry.php 的兜底重试调用
 *     sanitize_chat_messages() 把 developer 降级为 system 后重试成功。
 * 这样按上游实际能力分流，避免预先降级损失 developer 语义。
 * 其他渠道（anthropic/workbuddy/geminicli/…）各自有专用 prepare 逻辑，不走这里。
 *
 * @param array $body 已按源映射的请求体（OpenAI chat 形状）
 * @return array
 */
function upstream_normalize_openai_body(array $body): array
{
    if (isset($body['messages']) && is_array($body['messages'])) {
        $messages = [];
        $stripped = 0; // 质量诊断（设计 8.3）：被剥掉 reasoning_content 的消息数
        foreach ($body['messages'] as $m) {
            if (!is_array($m)) {
                $messages[] = $m;
                continue;
            }
            if (isset($m['reasoning_content'])) {
                $stripped++;
            }
            unset($m['reasoning_content']);
            if (($m['role'] ?? '') === 'assistant' && ($m['content'] ?? null) === null) {
                $m['content'] = '';
            }
            $messages[] = $m;
        }
        $body['messages'] = $messages;
        // 只记录、不改行为：观察是否有模型因丢掉思考链路而表现异常（设计 8.3「先记录，再决定是否分级」）
        if ($stripped > 0) {
            quality_record(['reasoning_content_stripped' => $stripped]);
        }
    }
    return $body;
}

/**
 * 组装上游请求（URL = base_url 原样，与后台「上游完整URL(含路径)」的语义一致）。
 * @return array{url:string, headers:array, payload:string}
 */
function upstream_build_request(array $source, string $upstreamKey, array $body, bool $stream): array
{
    $url = rtrim((string)$source['base_url'], '/');
    $rawPayload = false;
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
    } elseif (upstream_is_qoder($source)) {
        // Qoder：请求体要 Encode=1 编码，签名覆盖编码后的字节，故 payload 是裸字符串，
        // 不能再走统一的 json_encode。未登录（无 uid）时上游必然 401，这里直接拒绝。
        require_once __DIR__ . '/qoder-upstream.php';
        require_once __DIR__ . '/qoder-token.php';
        $cred = qoder_resolve_credential($upstreamKey, (int)($source['_key_id'] ?? 0));
        if ($cred === null || (string)($cred['uid'] ?? '') === '') {
            throw new RuntimeException('Qoder 渠道凭据不可用：缺少 token/uid，请重新做 PAT 登录');
        }
        $built = qoder_build_request($source, $cred, $body);
        $headers = $built['headers'];
        $payload = $built['payload'];
        $rawPayload = true;
    } elseif (upstream_is_qwencode($source)) {
        // Qwen Code：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与官方身份头。
        // 凭据带 refreshToken 时顺带续期并回写 source_keys（见 qwencode-token.php）。
        // 按需加载（原因见文件顶部注释），故障只影响本渠道。
        require_once __DIR__ . '/qwencode-upstream.php';
        require_once __DIR__ . '/qwencode-token.php';
        $cred = qwen_resolve_credential($upstreamKey, (int)($source['_key_id'] ?? 0));
        if ($cred === null || (string)($cred['accessToken'] ?? '') === '') {
            throw new RuntimeException('Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录');
        }
        $built = qwen_build_request($source, $cred, $body, $stream);
        $headers = $built['headers'];
        $payload = $built['payload'];
        $rawPayload = true;
    } elseif (upstream_is_iflow($source)) {
        // iFlow：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与 iFlow-Cli 身份头。
        // 按需加载（原因见文件顶部注释），故障只影响本渠道。
        require_once __DIR__ . '/iflow-upstream.php';
        require_once __DIR__ . '/iflow-auth.php';
        $cred = iflow_parse_credential($upstreamKey);
        if ($cred === null) {
            throw new RuntimeException('iFlow 渠道凭据不可用：请填写有效 API Key');
        }
        $built = iflow_build_request($source, $cred, $body, $stream);
        $headers = $built['headers'];
        $payload = $built['payload'];
        $rawPayload = true;
    } elseif (upstream_is_kiro($source)) {
        // Kiro：私有 JSON + AWS Event Stream，先把凭据续期、自举 profileArn 再构造请求。
        // 按需加载（原因见文件顶部注释），故障只影响本渠道。
        require_once __DIR__ . '/kiro-upstream.php';
        require_once __DIR__ . '/kiro-token.php';
        require_once __DIR__ . '/kiro-profile.php';
        $keyId = (int)($source['_key_id'] ?? 0);
        $useProxy = !empty($source['use_proxy']);
        $cred = kiro_resolve_credential($upstreamKey, $keyId, $useProxy);
        if ($cred === null || (string)($cred['accessToken'] ?? '') === '') {
            throw new RuntimeException('Kiro 渠道凭据不可用：缺少 accessToken，请重新做设备码登录');
        }
        $cred = kiro_ensure_profile($cred, $keyId, $useProxy);
        $built = kiro_build_request($source, $cred, $body, $stream);
        $url = $built['url'];
        $headers = $built['headers'];
        $payload = $built['payload'];
        $rawPayload = true;
    } elseif (upstream_is_geminicli($source)) {
        require_once __DIR__ . '/geminicli-upstream.php'; // 按需加载，见文件顶部；续期+项目发现都在此
        [$url, $headers, $payload] = geminicli_prepare_request($source, $upstreamKey, $body, $stream);
        $rawPayload = true;
    } elseif (upstream_is_trae($source)) {
        // Trae：私有 agent JSON + SSE；凭据为后台上传 storage.json 解密后的最小凭据 JSON。
        // 按需加载（原因见文件顶部），故障只影响本渠道。
        require_once __DIR__ . '/trae-upstream.php';
        require_once __DIR__ . '/trae-auth.php';
        $cred = trae_parse_credential_json($upstreamKey);
        if ($cred === null) {
            throw new RuntimeException('Trae 渠道凭据不可用：请上传 storage.json 或重新粘贴凭据 JSON');
        }
        $built = trae_build_request($source, $cred, $body, $stream);
        $url = $built['url'];
        $headers = $built['headers'];
        $payload = $built['payload'];
        $rawPayload = true;
    } else {
        $headers = [
            'Content-Type: application/json',
            'Authorization: Bearer ' . $upstreamKey,
            'User-Agent: api-gateway/1.0',
        ];
        $payload = upstream_normalize_openai_body($body);
    }
    $headers = merge_extra_headers($headers, (string)($source['extra_headers'] ?? ''));
    return [
        'url'     => $url,
        'headers' => $headers,
        // 用 json_encode_body 兜底非法 UTF-8：否则编码失败会发出空 body，
        // 上游回 InvalidParameter（见 common/request_helpers.php）
        'payload' => $rawPayload ? (string)$payload : json_encode_body($payload),
    ];
}

/** 上游非流式响应归一为 chat 形状 JSON 字符串（OpenAI 源原样返回） */
function upstream_response_to_chat(array $source, string $raw): string
{
    if (upstream_is_anthropic($source)) {
        return anthropic_body_to_chat($raw);
    }
    if (upstream_is_qoder($source)) {
        // Qoder 即使 stream=false 也回 SSE 信封；这里聚合出一个 chat.completion
        require_once __DIR__ . '/qoder-stream.php';
        return qoder_completion_from_sse($raw);
    }
    if (upstream_is_kiro($source)) {
        // Kiro 无论 stream 参数都回 AWS Event Stream 二进制帧，聚合出一个 chat.completion
        require_once __DIR__ . '/kiro-stream.php';
        return kiro_completion_from_events($raw);
    }
    if (upstream_is_geminicli($source)) { require_once __DIR__ . '/geminicli-response.php'; return geminicli_completion_from_json($raw); }
    if (upstream_is_trae($source)) {
        // Trae 无论 stream 参数都回 SSE 事件流，聚合出一个 chat.completion
        require_once __DIR__ . '/trae-aggregate.php';
        return trae_completion_from_sse($raw);
    }
    if (upstream_is_iflow($source)) {
        // iFlow 无效 Key 实测回 HTTP 200 + 应用层错误信封；归一成 OpenAI error，
        // 避免客户端把 {"status":"434","msg":"..."} 当成正常 completion。
        require_once __DIR__ . '/iflow-upstream.php';
        $err = iflow_app_error($raw);
        if ($err !== null) {
            return (string)json_encode(
                ['error' => ['message' => $err, 'type' => 'iflow_error']],
                JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES
            );
        }
        return $raw;
    }
    return $raw;
}
