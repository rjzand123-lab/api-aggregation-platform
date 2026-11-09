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
require_once __DIR__ . '/proxy-request-once.php';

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

