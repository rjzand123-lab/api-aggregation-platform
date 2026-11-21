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
    // 捕获 Location：上游返回 3xx 时用来告诉管理员「正确的地址是什么」
    $location = '';
    $opts[CURLOPT_HEADERFUNCTION] = static function ($ch, $line) use (&$location): int {
        if (stripos($line, 'Location:') === 0) {
            $location = trim(substr($line, 9));
        }
        return strlen($line);
    };
    curl_setopt_array($ch, $opts);
    $body = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = curl_error($ch);
    $ms   = (int)round(curl_getinfo($ch, CURLINFO_TOTAL_TIME) * 1000);
    return ['http' => $http, 'body' => (string)$body, 'err' => $err, 'ms' => $ms, 'location' => $location];
}

/** 上游 3xx 的可读错误：中转站不跟随重定向（安全策略），必须让管理员知道改成什么地址 */
function api_probe_redirect_error(int $http, string $location): string
{
    $msg = '上游返回重定向 HTTP ' . $http;
    if ($location !== '') {
        $msg .= '，目标：' . $location;
    }
    return $msg . '。中转站不跟随重定向（安全策略），请把该源的上游完整 URL 改成最终地址'
        . '（常见原因：少了末尾的 /chat/completions 之类的路径，或地址被换成了 http）。';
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
