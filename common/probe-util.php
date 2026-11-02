<?php
/**
 * 上游探测工具函数：通用 cURL 探测、错误提取
 * 被 common/probe.php require。
 */
declare(strict_types=1);

/** 通用 cURL 探测请求（不写日志、不计数） */
function api_probe_request(string $method, string $url, string $apiKey, ?string $payload, array $headers = [], bool $useProxy = false): array
{
    $ch = curl_init($url);
    $opts = [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 5,
        CURLOPT_TIMEOUT        => 30,
        CURLOPT_HTTPHEADER     => array_merge(['Authorization: Bearer ' . $apiKey, 'User-Agent: api-gateway/1.0 (probe)'], $headers),
    ];
    if ($method === 'POST') {
        $opts[CURLOPT_POST] = true;
        $opts[CURLOPT_POSTFIELDS] = (string)$payload;
    }
    if ($useProxy) {
        curl_apply_proxy($ch, ['use_proxy' => 1]);
    }
    curl_setopt_array($ch, $opts);
    $body = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = curl_error($ch);
    $ms   = (int)round(curl_getinfo($ch, CURLINFO_TOTAL_TIME) * 1000);
    return ['http' => $http, 'body' => (string)$body, 'err' => $err, 'ms' => $ms];
}

/** 提取上游响应可读错误 */
function api_probe_err(string $body, string $fallback): string
{
    $j = json_decode($body, true);
    if (is_array($j)) {
        if (isset($j['error']['message'])) return (string)$j['error']['message'];
        if (isset($j['error'])) return is_string($j['error']) ? $j['error'] : (string)json_encode($j['error'], JSON_UNESCAPED_UNICODE);
        if (isset($j['message'])) return (string)$j['message'];
    }
    $trim = trim($body);
    return $trim !== '' ? $fallback . '（响应：' . mb_substr($trim, 0, 200, 'UTF-8') . '）' : $fallback;
}
