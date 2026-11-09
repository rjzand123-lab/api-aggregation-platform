<?php
/**
 * Qwen Code 凭据生命周期（protocol=qwen-code 专用）
 *
 * 职责：
 *   1. 统一的 x-www-form-urlencoded 请求（官方 OAuth 端点只认表单，不认 JSON）
 *   2. token 响应归一成凭据结构
 *   3. access token 过期前 30s 用 refresh_token 续期，并密文回写 source_keys
 *
 * 设备码发起/轮询在 common/qwencode-device.php（需要 settings 暂存 code_verifier）。
 * 安全：token 只在内存与数据库密文中流转；本文件不打印任何 token，也不写日志。
 *
 * 关联：common/qwencode-auth.php（纯函数/常量）、common/crypt.php、common/redis.php
 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/redis.php';
require_once __DIR__ . '/qwencode-auth.php';

/** 续期并发锁 TTL（秒） */
const QWEN_REFRESH_LOCK_TTL = 20;

/**
 * 发一次表单请求，不抛异常。
 * @param array<string,string> $form
 * @return array{http:int,body:string,err:string}
 */
function qwen_http(string $url, array $form, bool $useProxy = false): array
{
    $ch = curl_init($url);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 6,
        CURLOPT_TIMEOUT        => 20,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => http_build_query($form, '', '&', PHP_QUERY_RFC3986),
        CURLOPT_HTTPHEADER     => [
            'Content-Type: application/x-www-form-urlencoded',
            'Accept: application/json',
            // 与官方 CLI 同款身份；上游对空 UA 更易触发风控
            'User-Agent: QwenCode/' . QWEN_CLIENT_VERSION . ' (linux; x64)',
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

/**
 * token 端点响应 → 凭据结构（刷新时保留旧 refreshToken / resourceUrl）。
 * @param array $doc 上游 JSON
 * @param array $old 旧凭据（可空）
 */
function qwen_credential_from_token(array $doc, array $old = []): array
{
    $cred = [
        'accessToken'  => (string)($doc['access_token'] ?? ''),
        'refreshToken' => (string)($doc['refresh_token'] ?? ($old['refreshToken'] ?? '')),
        'expiresAtMs'  => qwen_token_expiry($doc),
        'resourceUrl'  => trim((string)($doc['resource_url'] ?? ($old['resourceUrl'] ?? ''))),
    ];
    if ($cred['expiresAtMs'] <= 0) {
        $cred['expiresAtMs'] = (int)(microtime(true) * 1000) + 3600000; // 上游没给就保守按 1h
    }
    return $cred;
}

/** 用 refresh_token 换新 token；失败返回 null（调用方继续用旧 token，由上游 401 暴露） */
function qwen_refresh_token(array $cred, bool $useProxy = false): ?array
{
    $rt = trim((string)($cred['refreshToken'] ?? ''));
    if ($rt === '') {
        return null;
    }
    $r = qwen_http(QWEN_TOKEN_URL, [
        'grant_type'    => 'refresh_token',
        'refresh_token' => $rt,
        'client_id'     => QWEN_CLIENT_ID,
    ], $useProxy);
    if ($r['err'] !== '' || $r['http'] < 200 || $r['http'] >= 300) {
        return null;
    }
    $j = json_decode($r['body'], true);
    if (!is_array($j) || (string)($j['access_token'] ?? '') === '') {
        return null;
    }
    return qwen_credential_from_token($j, $cred);
}

/** 续期并密文回写 source_keys（Redis 短锁防并发轮换） */
function qwen_refresh_and_persist(array $cred, int $sourceKeyId): ?array
{
    $r = $sourceKeyId > 0 ? redis() : null;
    $locked = false;
    if ($r) {
        try {
            $locked = (bool)$r->set('qwen_refresh_lock:' . $sourceKeyId, '1', ['nx', 'ex' => QWEN_REFRESH_LOCK_TTL]);
        } catch (\Throwable $e) {
            $locked = false;
        }
        if (!$locked) {
            return null; // 其它进程正在续期，本次沿用手上 token
        }
    }
    try {
        $fresh = qwen_refresh_token($cred);
        if ($fresh === null) {
            return null;
        }
        if ($sourceKeyId > 0) {
            db()->prepare('UPDATE source_keys SET key_value = ? WHERE id = ?')
                ->execute([key_encrypt(qwen_serialize_credential($fresh)), $sourceKeyId]);
        }
        return $fresh;
    } finally {
        if ($r && $locked) {
            try { $r->del('qwen_refresh_lock:' . $sourceKeyId); } catch (\Throwable $e) {}
        }
    }
}

/** 取本次请求可用凭据（必要时先续期）；解析失败返回 null */
function qwen_resolve_credential(string $plainKey, int $sourceKeyId = 0): ?array
{
    $cred = qwen_parse_credential($plainKey);
    if ($cred === null) {
        return null;
    }
    if (!qwen_needs_refresh($cred)) {
        return $cred;
    }
    // 没有 refresh_token 时无法续期，直接把旧 token 交给上游（401 会明确暴露）
    if (trim((string)($cred['refreshToken'] ?? '')) === '') {
        return $cred;
    }
    return qwen_refresh_and_persist($cred, $sourceKeyId) ?? $cred;
}
