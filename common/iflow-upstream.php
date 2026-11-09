<?php
/**
 * iFlow（心流）对话上游：请求构造（protocol=iflow 专用）
 *
 * 上游是**标准 OpenAI 兼容**接口（apis.iflow.cn/v1/chat/completions），请求体
 * 原样透传，本文件只做三件事：补 Bearer、补官方 CLI 身份头、按 stream 语义对齐。
 *
 * 已知坑（报告 3.5）：glm-* / deepseek-r1 需要注入 thinking 参数。
 * 见下面 iflow_prepare_body() 的 TODO——在拿到可核对的客户端抓包前不猜字段格式。
 *
 * 关联：common/iflow-auth.php（凭据/UA/默认地址）、common/proxy-upstream.php（分派）
 */
declare(strict_types=1);

require_once __DIR__ . '/iflow-auth.php';

/**
 * 推理地址：后台配置的 base_url 优先（完整含 /chat/completions），否则用官方地址。
 */
function iflow_endpoint(array $source): string
{
    $base = rtrim(trim((string)($source['base_url'] ?? '')), '/');
    return $base !== '' ? $base : IFLOW_DEFAULT_CHAT_URL;
}

/**
 * 上游请求头（不含源自定义头，由 merge_extra_headers 统一追加）。
 * @return array<int,string>
 */
function iflow_upstream_headers(string $apiKey, bool $stream): array
{
    return [
        'Authorization: Bearer ' . $apiKey,
        'Content-Type: application/json',
        'Accept: ' . ($stream ? 'text/event-stream' : 'application/json'),
        'Cache-Control: no-cache',
        'Accept-Encoding: identity',
        'User-Agent: ' . IFLOW_USER_AGENT,
    ];
}

/**
 * 请求体透传：只按调用方语义对齐 stream 标记，其余字段（tools/temperature/…）原样保留。
 */
function iflow_prepare_body(array $body, bool $stream): array
{
    if ($stream) {
        $body['stream'] = true;
    } elseif (isset($body['stream'])) {
        $body['stream'] = false;
    }
    // TODO(thinking)：报告 3.5 指出 glm-* / deepseek-r1 需要注入 thinking 参数（按模型前缀判断）。
    // 官方字段名/取值尚未拿到可核对证据（不同版本可能是 enable_thinking / thinking / reasoning_effort），
    // 按「不改请求体」实现最简版。等真实 Key 到位后抓一次官方 CLI 请求，再按实际格式补，
    // 不要凭猜测写字段——错误字段会被上游 400 拒绝。
    return $body;
}

/**
 * 识别 iFlow 的应用层错误信封。
 * 实测：无效 Key 时上游返回 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}，
 * 而不是 HTTP 401——必须按错误处理，否则会被当成正常回复。
 * @return string|null 有错误时返回中文文案，否则 null
 */
function iflow_app_error(string $raw): ?string
{
    $j = json_decode($raw, true);
    if (!is_array($j) || isset($j['choices']) || isset($j['data'])) {
        return null;
    }
    if (!isset($j['msg'], $j['status'])) {
        return null;
    }
    return 'iFlow 返回错误（status=' . (string)$j['status'] . '）：' . (string)$j['msg'];
}

/**
 * 构造 iFlow 对话请求。
 *
 * @return array{url:string,headers:array<int,string>,payload:string}
 * @throws RuntimeException 凭据缺失 / 模型名缺失
 */
function iflow_build_request(array $source, array $cred, array $body, bool $stream): array
{
    $key = trim((string)($cred['apiKey'] ?? ''));
    if ($key === '' || !iflow_key_ok($key)) {
        throw new RuntimeException('iFlow 渠道凭据不可用：缺少有效 API Key，请在后台重新填写');
    }
    if (trim((string)($body['model'] ?? '')) === '') {
        throw new RuntimeException('缺少模型名');
    }
    return [
        'url'     => iflow_endpoint($source),
        'headers' => iflow_upstream_headers($key, $stream),
        'payload' => (string)json_encode(
            iflow_prepare_body($body, $stream),
            JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES
        ),
    ];
}

/**
 * 流式请求下的应用层错误识别：iFlow 可能回 HTTP 200 + JSON 信封（如 {"status":"434","msg":...}）。
 * 返回非空字符串表示「这一帧是错误、不是 SSE」，调用方应中断并上报。
 */
function iflow_stream_error(string $chunk): ?string
{
    $head = ltrim($chunk);
    if ($head === '' || $head[0] !== '{') {
        return null;
    }
    $j = json_decode($head, true);
    $msg = is_array($j) && isset($j['msg']) ? (string)$j['msg'] : '上游返回非流式错误响应';
    return '上游错误：' . $msg;
}
