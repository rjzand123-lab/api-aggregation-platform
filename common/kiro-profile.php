<?php
/**
 * Kiro profileArn 自举（protocol=kiro 专用）
 *
 * AWS SSO OIDC（Builder ID）只签 accessToken，推理时还必须带 profileArn，
 * 缺失会被上游 403 AccessDeniedException。这里带 Bearer 调 ListAvailableProfiles
 * 取第一个 profile 的 arn，并回写 source_keys。
 *
 * 端点大小写敏感：ListAvailableProfiles 写成小写会返回 UnknownOperationException。
 * 主端点用报告实测的 codewhisperer.{region}.amazonaws.com；新版 runtime.{region}.kiro.dev
 * 也提供同一操作，作为兜底（两者都失败才放弃）。
 *
 * 关联：common/kiro-auth.php、common/kiro-token.php、common/kiro-upstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/kiro-auth.php';

/** 该区域的 profile 端点列表（先旧后新） */
function kiro_profile_urls(string $region): array
{
    $r = preg_match('/^[a-z]{2}-[a-z]+-\d$/', $region) === 1 ? $region : KIRO_OIDC_REGION;
    return [
        'https://codewhisperer.' . $r . '.amazonaws.com/ListAvailableProfiles',
        'https://runtime.' . $r . '.kiro.dev/ListAvailableProfiles',
    ];
}

/**
 * GET 一个 profile 端点；成功返回 profileArn，失败返回 null。
 * @return array{arn:?string,http:int,error:string}
 */
function kiro_profile_get(string $url, string $accessToken, bool $useProxy): array
{
    $ch = curl_init($url);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 6,
        CURLOPT_TIMEOUT        => 20,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPGET        => true,
        CURLOPT_HTTPHEADER     => [
            'Authorization: Bearer ' . $accessToken,
            'Content-Type: application/x-amz-json-1.0',
            'Accept: application/json',
            'User-Agent: aws-sdk-js/1.0.34 ua/2.1 os/linux lang/js api/codewhispererstreaming#1.0.34 m/E KiroIDE-' . KIRO_CLIENT_VERSION,
        ],
    ]);
    if ($useProxy && function_exists('curl_apply_proxy')) {
        curl_apply_proxy($ch, ['use_proxy' => 1]);
    }
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);
    if ($err !== '' || $http < 200 || $http >= 300) {
        return ['arn' => null, 'http' => $http, 'error' => $err !== '' ? $err : 'HTTP ' . $http];
    }
    $j = json_decode(is_string($raw) ? $raw : '', true);
    $profiles = is_array($j) ? ($j['profiles'] ?? []) : [];
    foreach (is_array($profiles) ? $profiles : [] as $p) {
        $arn = is_array($p) ? trim((string)($p['arn'] ?? $p['profileArn'] ?? '')) : '';
        if ($arn !== '') {
            return ['arn' => $arn, 'http' => $http, 'error' => ''];
        }
    }
    return ['arn' => null, 'http' => $http, 'error' => '响应里没有 profiles[].arn'];
}

/** 拉 profileArn（依次尝试旧/新端点）；全失败返回 null */
function kiro_profile_fetch(string $accessToken, string $region, bool $useProxy = false): ?string
{
    foreach (kiro_profile_urls($region) as $url) {
        $r = kiro_profile_get($url, $accessToken, $useProxy);
        if (($r['arn'] ?? null) !== null) {
            return (string)$r['arn'];
        }
    }
    return null;
}

/**
 * 确保凭据带 profileArn：缺失时联网取一次，成功则密文回写 source_keys。
 * 取不到时原样返回（由上游 403 暴露具体原因，不在这里吞掉凭据）。
 */
function kiro_ensure_profile(array $cred, int $sourceKeyId = 0, bool $useProxy = false): array
{
    if ((string)($cred['profileArn'] ?? '') !== '') {
        return $cred;
    }
    $arn = kiro_profile_fetch((string)($cred['accessToken'] ?? ''), (string)($cred['region'] ?? KIRO_OIDC_REGION), $useProxy);
    if ($arn === null) {
        return $cred;
    }
    $cred['profileArn'] = $arn;
    if ($sourceKeyId > 0) {
        try {
            db()->prepare('UPDATE source_keys SET key_value = ? WHERE id = ?')
                ->execute([key_encrypt(kiro_serialize_credential($cred)), $sourceKeyId]);
        } catch (\Throwable $e) {
            // 回写失败不影响本次请求
        }
    }
    return $cred;
}
