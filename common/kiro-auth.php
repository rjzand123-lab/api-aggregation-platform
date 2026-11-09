<?php
/**
 * Kiro（AWS Kiro IDE / Amazon Q Developer）凭据结构与 OIDC 基础请求
 *
 * 凭据明文 JSON 形状（source_keys.key_value，AES-256-GCM 密文）：
 *   {"clientId","clientSecret","accessToken","refreshToken",
 *    "expiresAtMs","profileArn","region"}
 *
 * 端点（2026-11 实测，见 docs/relay-providers-research.md 3.1）：
 *   POST https://oidc.{region}.amazonaws.com/client/register
 *   POST https://oidc.{region}.amazonaws.com/device_authorization
 *   POST https://oidc.{region}.amazonaws.com/token
 *
 * 本文件只做常量 / JSON 请求 / 凭据纯函数，不写库、不碰 settings：
 * 设备码流程见 common/kiro-device.php，续期见 common/kiro-token.php。
 *
 * 关联：common/kiro-token.php、common/kiro-device.php、common/kiro-profile.php、
 *       common/kiro-upstream.php、common/kiro-stream.php、common/kiro-catalog.php
 */
declare(strict_types=1);

/** 缺省 SSO 区域（Builder ID 实测可用） */
const KIRO_OIDC_REGION = 'us-east-1';
/** Builder ID 的 SSO 起始地址 */
const KIRO_START_URL = 'https://view.awsapps.com/start';
/** 设备码待授权状态保留秒数（AWS expiresIn 默认 600） */
const KIRO_DEVICE_TTL = 600;
/** access token 提前续期阈值（AWS 有效期约 1h） */
const KIRO_REFRESH_AHEAD_MS = 600000;
/** 设备码 grant type */
const KIRO_DEVICE_GRANT = 'urn:ietf:params:oauth:grant-type:device_code';
/** 伪装客户端版本（报告 3.1；上游升级后若被拒需同步调整） */
const KIRO_CLIENT_VERSION = '0.11.63';

/** 拼 OIDC 端点地址（region 用白名单校验，不把任意输入拼进主机名） */
function kiro_oidc_url(string $path, string $region = KIRO_OIDC_REGION): string
{
    $r = preg_match('/^[a-z]{2}-[a-z]+-\d$/', $region) === 1 ? $region : KIRO_OIDC_REGION;
    return 'https://oidc.' . $r . '.amazonaws.com' . $path;
}

/**
 * 发一次 JSON POST（OIDC 端点只认 JSON）。不抛异常。
 * @param array<string,mixed> $payload
 * @return array{http:int,body:string,err:string}
 */
function kiro_http(string $url, array $payload, bool $useProxy = false): array
{
    $ch = curl_init($url);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 6,
        CURLOPT_TIMEOUT        => 20,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => (string)json_encode($payload, JSON_UNESCAPED_SLASHES),
        CURLOPT_HTTPHEADER     => [
            'Content-Type: application/json',
            'Accept: application/json',
            'User-Agent: aws-sdk-js/1.0.34 KiroIDE-' . KIRO_CLIENT_VERSION,
        ],
    ]);
    if ($useProxy && function_exists('curl_apply_proxy')) {
        curl_apply_proxy($ch, ['use_proxy' => 1]);
    }
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);
    return ['http' => $http, 'body' => is_string($raw) ? $raw : '', 'err' => $err];
}

/** 解析凭据明文；形状不符返回 null（不把任意文本当凭据发给上游） */
function kiro_parse_credential(string $plain): ?array
{
    $plain = trim($plain);
    if ($plain === '' || strlen($plain) > 8192 || $plain[0] !== '{') {
        return null;
    }
    $j = json_decode($plain, true);
    if (!is_array($j)) {
        return null;
    }
    $access = trim((string)($j['accessToken'] ?? $j['access_token'] ?? ''));
    if ($access === '' || strlen($access) > 8192) {
        return null;
    }
    $region = preg_match('/^[a-z]{2}-[a-z]+-\d$/', (string)($j['region'] ?? '')) === 1
        ? (string)$j['region'] : KIRO_OIDC_REGION;
    return [
        'clientId'     => trim((string)($j['clientId'] ?? $j['client_id'] ?? '')),
        'clientSecret' => trim((string)($j['clientSecret'] ?? $j['client_secret'] ?? '')),
        'accessToken'  => $access,
        'refreshToken' => trim((string)($j['refreshToken'] ?? $j['refresh_token'] ?? '')),
        'expiresAtMs'  => (int)($j['expiresAtMs'] ?? $j['expiry_date'] ?? 0),
        'profileArn'   => trim((string)($j['profileArn'] ?? $j['profile_arn'] ?? '')),
        'region'       => $region,
    ];
}

/** 序列化凭据（写库 / 返回管理员；空字段不落库） */
function kiro_serialize_credential(array $c): string
{
    $out = [
        'clientId'     => (string)($c['clientId'] ?? ''),
        'clientSecret' => (string)($c['clientSecret'] ?? ''),
        'accessToken'  => (string)($c['accessToken'] ?? ''),
        'refreshToken' => (string)($c['refreshToken'] ?? ''),
        'expiresAtMs'  => (int)($c['expiresAtMs'] ?? 0),
        'profileArn'   => (string)($c['profileArn'] ?? ''),
        'region'       => (string)($c['region'] ?? KIRO_OIDC_REGION),
    ];
    return (string)json_encode($out, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
}

/** 距过期不足阈值即需续期；有效期未知时不盲目刷新 */
function kiro_needs_refresh(array $cred): bool
{
    $exp = (int)($cred['expiresAtMs'] ?? 0);
    if ($exp <= 0) {
        return false;
    }
    return $exp - (int)(microtime(true) * 1000) < KIRO_REFRESH_AHEAD_MS;
}

/** token 响应 → 凭据（保留旧 refreshToken / profileArn / client 信息） */
function kiro_credential_from_token(array $doc, array $old): array
{
    $in = $doc['expiresIn'] ?? $doc['expires_in'] ?? 0;
    $expMs = is_numeric($in) && (float)$in > 0
        ? (int)((time() + (float)$in) * 1000)
        : (int)(microtime(true) * 1000) + 3600000;
    return [
        'clientId'     => (string)($old['clientId'] ?? ''),
        'clientSecret' => (string)($old['clientSecret'] ?? ''),
        'accessToken'  => (string)($doc['accessToken'] ?? $doc['access_token'] ?? ''),
        'refreshToken' => (string)($doc['refreshToken'] ?? $doc['refresh_token'] ?? ($old['refreshToken'] ?? '')),
        'expiresAtMs'  => $expMs,
        'profileArn'   => (string)($old['profileArn'] ?? ''),
        'region'       => (string)($old['region'] ?? KIRO_OIDC_REGION),
    ];
}
