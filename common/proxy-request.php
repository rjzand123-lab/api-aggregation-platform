<?php
/**
 * 代理请求转发：cURL 转发、流式处理、错误处理
 * 协议相关部分（请求成形 / 响应归一 / 流式转换）见 proxy-upstream.php 与 proxy-stream-pipe.php
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/proxy-mihomo.php';
require_once __DIR__ . '/proxy-utils.php';
require_once __DIR__ . '/proxy-upstream.php';
require_once __DIR__ . '/proxy-stream-pipe.php';
require_once __DIR__ . '/proxy-retry.php';
require_once __DIR__ . '/proxy-failover.php';
require_once __DIR__ . '/proxy-logger.php';
require_once __DIR__ . '/proxy-repetition.php';

/**
 * 为 cURL 句柄应用代理选项（源开启 use_proxy 且已配置全局代理时）。
 * @param \CurlHandle $ch
 * @param array $source API源记录
 */
function curl_apply_proxy(\CurlHandle $ch, array $source): void
{
    if (empty($source['use_proxy'])) {
        return;
    }
    $p = proxy_config();
    if ($p === null) {
        return;
    }
    $host = (string)$p['host'];
    $port = (int)$p['port'];
    if ($host === '' || $port < 1) {
        return;
    }
    $type = (string)($p['type'] ?? 'http');
    $proxyUrl = $host . ':' . $port;
    curl_setopt($ch, CURLOPT_PROXY, $proxyUrl);
    if ($type === 'socks4') {
        curl_setopt($ch, CURLOPT_PROXYTYPE, CURLPROXY_SOCKS4);
    } elseif ($type === 'socks5') {
        curl_setopt($ch, CURLOPT_PROXYTYPE, CURLPROXY_SOCKS5);
    } else {
        curl_setopt($ch, CURLOPT_PROXYTYPE, CURLPROXY_HTTP);
    }
    $user = (string)($p['user'] ?? '');
    if ($user !== '') {
        curl_setopt($ch, CURLOPT_PROXYUSERPWD, $user . ':' . (string)($p['pass'] ?? ''));
    }
}

/**
 * 转发请求到指定源。上游协议由 source['protocol'] 决定，响应一律归一为 chat 形状。
 * @param array  $source API源记录
 * @param string $upstreamKey 上游密钥明文（调用方已解密；多Key时由 proxy_with_failover 选定）
 * @param array  $body   请求体(已按源映射，内部规范格式=OpenAI chat)
 * @param bool   $stream 是否流式
 * @param string $outProtocol 输出协议：'chat' | 'responses' | 'anthropic'
 * @param bool   $repDetect 密钥级复读熔断开关：true 时流式输出挂载复读检测（检测到复读死循环强制截断）
 * @param array|null $usageRef 引用参数：流式时用于回传捕获到的 usage（含缓存token）
 * @return array ['ok'=>bool, 'http'=>int, 'body'=>string, 'error'=>string, 'retry_after'=>int|null]
 */
function forward_request(array $source, string $upstreamKey, array $body, bool $stream, string $outProtocol = 'chat', bool $repDetect = false, ?array &$usageRef = null): array
{
    $result = forward_request_once($source, $upstreamKey, $body, $stream, $outProtocol, $repDetect, $usageRef);
    // WorkBuddy 401 兜底：token 被上游提前作废时强制刷新一次再重试。
    // 只在「还没向客户端吐出任何内容」时重试——流式已输出半截时重试会造成两段回复。
    if ($result['ok'] || (int)$result['http'] !== 401 || !upstream_is_workbuddy($source)) {
        return $result;
    }
    // 按需加载：顶层 require 会波及全部渠道，此处只在本渠道的 401 分支加载
    require_once __DIR__ . '/workbuddy-auth.php';
    $cred = workbuddy_parse_credential($upstreamKey);
    if ($cred === null || (string)$cred['refreshToken'] === '') {
        return $result;
    }
    $fresh = workbuddy_refresh_and_persist($cred, (int)($source['_key_id'] ?? 0));
    if ($fresh === null) {
        return $result;
    }
    // 用新凭据重试一次；usage 引用需重置，避免上一次残留
    $usageRef = null;
    return forward_request_once($source, workbuddy_serialize_credential($fresh), $body, $stream, $outProtocol, $repDetect, $usageRef);
}

/**
 * 单次转发（不含 WorkBuddy 刷新重试逻辑）。
 * 语义与原先的 forward_request 完全一致，拆分出来只为让 401 兜底能安全重入。
 */
function forward_request_once(array $source, string $upstreamKey, array $body, bool $stream, string $outProtocol = 'chat', bool $repDetect = false, ?array &$usageRef = null): array
{
    // 每次尝试前清除首字节打点：换 Key / 401 兜底重入后，TTFT 应反映最终这次尝试
    stream_ttft_reset();
    $up = upstream_build_request($source, $upstreamKey, $body, $stream);
    $ch = curl_init($up['url']);
    $retryAfter = null;
    $errBuf  = '';
    $isErr   = null;
    $repStopped = false;
    $streamErr  = null;
    $frSeen     = false;
    $streamMeta = [];
    $anthropicConverter = null;
    // 源开启「走代理」时，经全局代理转发（国内无法直连的上游）
    curl_apply_proxy($ch, $source);
    curl_setopt_array($ch, [
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => $up['payload'],
        CURLOPT_HTTPHEADER     => $up['headers'],
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => 300,
        CURLOPT_CONNECTTIMEOUT => 10,
        // 安全：不跟随上游 30x 重定向，防止被重定向到内网/非预期地址（缩小 SSRF 面）
        CURLOPT_FOLLOWLOCATION => false,
        // 捕获 Retry-After 头（上游 429 时用于 429 挂起重试的等待间隔）
        CURLOPT_HEADERFUNCTION => function ($ch, $line) use (&$retryAfter): int {
            if (stripos($line, 'Retry-After:') === 0) {
                $v = trim(substr($line, 12));
                if (is_numeric($v)) {
                    $retryAfter = (int)$v;
                }
            }
            return strlen($line);
        },
    ]);
    if ($stream) {
        // 流式错误处理：4xx/5xx 的错误 body 不吐给客户端，缓存起来留给调用方作为错误信息
        // （否则客户端会把 JSON 错误当 SSE 数据解析/白等）。转换与复读检测见 proxy-stream-pipe.php。
        curl_setopt($ch, CURLOPT_WRITEFUNCTION, make_stream_writer(
            $source,
            $outProtocol,
            $usageRef,
            $errBuf,
            $isErr,
            $repStopped,
            $streamErr,
            $frSeen,
            $streamMeta,
            (string)($body['model'] ?? ''),
            $anthropicConverter,
            $repDetect
        ));
    }
    $respBody = curl_exec($ch);
    $httpCode = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $curlErr  = curl_error($ch);
    // 复读截断：WRITEFUNCTION 返回 0 会让 curl 报 "Failure writing output to destination"，
    // 这是主动截断而非上游失败——内容已通过 WRITEFUNCTION 输出完毕，应视为成功。
    if ($stream && !empty($repStopped)) {
        $respBody = true;
        $curlErr  = '';
    }
    // 流式错误时 respBody 为 true（WRITEFUNCTION 接管了输出），需用缓存的错误 body 覆盖
    if ($stream && $httpCode >= 400 && $errBuf !== '') {
        $respBody = $errBuf;
    }
    // PHP 8.0+ 句柄自动释放，无需 curl_close()

    if ($respBody === false) {
        if ($streamErr !== null && $streamErr !== '') {
            // 上游以 SSE error 事件收尾（HTTP 仍是 200）：按失败上报，避免客户端半截流白等
            return ['ok' => false, 'http' => $httpCode, 'body' => '', 'error' => $streamErr, 'retry_after' => $retryAfter];
        }
        return ['ok' => false, 'http' => 0, 'body' => '', 'error' => '上游请求失败: ' . $curlErr, 'retry_after' => $retryAfter];
    }
    // 流式传输中途断开（已收到响应头但 body 未传完）：必须标记失败，否则客户端收到半截 SSE
    // 却无 [DONE] 会白等到自身超时断开（表现为"请求自动结束"）。复读截断已清空 $curlErr，不误判。
    if ($stream && $curlErr !== '' && $httpCode > 0) {
        return ['ok' => false, 'http' => $httpCode, 'body' => (string)$errBuf, 'error' => '上游传输中断: ' . $curlErr, 'retry_after' => $retryAfter];
    }
    // 流式成功时 $respBody 为 bool true（输出已由 WRITEFUNCTION 接管），归一为空串；
    // 流式失败时它是缓存的上游错误 body，必须带回给调用方透传。
    $raw = upstream_response_to_chat($source, is_string($respBody) ? $respBody : '');
    if ($httpCode >= 400) {
        return ['ok' => false, 'http' => $httpCode, 'body' => $raw, 'error' => '上游返回 HTTP ' . $httpCode, 'retry_after' => $retryAfter];
    }
    // Anthropic 源兜底：流结束时刷新残留缓冲并补末帧（如果上游漏发 message_stop）
    if ($stream && $anthropicConverter !== null) {
        $flushed = $anthropicConverter('');
        if ($flushed !== '') {
            echo $flushed;
            if (ob_get_level() > 0) {
                ob_flush();
            }
            flush();
        }
    }
    // chat 客户端兜底：流式成功但从未见过 finish_reason 帧（上游漏发且未发 [DONE]），补合成末帧 + [DONE]
    if ($stream && $outProtocol === 'chat' && !$frSeen) {
        require_once __DIR__ . '/proxy-stream-pipe.php';
        echo chat_final_chunk($streamMeta, $usageRef);
        echo "data: [DONE]\n\n";
        if (ob_get_level() > 0) {
            ob_flush();
        }
        flush();
    }
    // 应用层错误信封兜底：部分反代上游在 HTTP 200 里回 {"error":...} 或 {"status":"434","msg":...}
    // （如 iFlow 无效 Key）。这类响应不是 completion，必须当失败处理——否则会被记成成功、
    // 不触发备源切换与源冷却，客户端也拿不到错误。归一时已改写成 OpenAI error 形状。
    if (!$stream && $httpCode >= 200 && $httpCode < 300) {
        $decoded = json_decode($raw, true);
        if (is_array($decoded) && isset($decoded['error']) && !isset($decoded['choices'])) {
            $msg = is_array($decoded['error'])
                ? (string)($decoded['error']['message'] ?? '上游返回错误')
                : (string)$decoded['error'];
            return ['ok' => false, 'http' => $httpCode, 'body' => $raw, 'error' => $msg, 'retry_after' => $retryAfter];
        }
    }
    return ['ok' => true, 'http' => $httpCode, 'body' => $raw, 'error' => '', 'retry_after' => $retryAfter];
}
