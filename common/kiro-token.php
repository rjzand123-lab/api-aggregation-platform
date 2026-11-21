<?php
/**
 * Kiro 凭据续期（protocol=kiro 专用）
 *
 * AWS SSO OIDC 的 token 端点同时承担「设备码换 token」和「refresh_token 续期」；
 * 本文件只负责续期与回写 source_keys，设备码流程见 common/kiro-device.php。
 *
 * 重要：AWS 每次 refresh 可能轮换 refreshToken，并发续期会把旧 token 用废，
 * 因此回写前抢 Redis 短锁；没抢到就沿用手上的 token（上游 401 会暴露）。
 *
 * 关联：common/kiro-auth.php（凭据结构）、common/crypt.php、common/redis.php、
 *       common/kiro-upstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/redis.php';
require_once __DIR__ . '/kiro-auth.php';

/** 用 refresh_token 换新 token；失败返回 null */
function kiro_refresh_token(array $cred, bool $useProxy = false): ?array
{
    $rt  = trim((string)($cred['refreshToken'] ?? ''));
    $cid = trim((string)($cred['clientId'] ?? ''));
    $sec = trim((string)($cred['clientSecret'] ?? ''));
    if ($rt === '' || $cid === '' || $sec === '') {
        return null;
    }
    $r = kiro_http(kiro_oidc_url('/token', (string)($cred['region'] ?? KIRO_OIDC_REGION)), [
        'clientId'     => $cid,
        'clientSecret' => $sec,
        'grantType'    => 'refresh_token',
        'refreshToken' => $rt,
    ], $useProxy);
    if ($r['err'] !== '' || $r['http'] < 200 || $r['http'] >= 300) {
        return null;
    }
    $j = json_decode($r['body'], true);
    if (!is_array($j) || trim((string)($j['accessToken'] ?? $j['access_token'] ?? '')) === '') {
        return null;
    }
    return kiro_credential_from_token($j, $cred);
}

/** 续期并密文回写 source_keys（抢不到锁返回 null，本次沿用旧 token） */
function kiro_refresh_and_persist(array $cred, int $sourceKeyId, bool $useProxy = false): ?array
{
    $r = $sourceKeyId > 0 ? redis() : null;
    $locked = false;
    if ($r) {
        try {
            $locked = (bool)$r->set('kiro_refresh_lock:' . $sourceKeyId, '1', ['nx', 'ex' => 20]);
        } catch (\Throwable $e) {
            $locked = false;
        }
        if (!$locked) {
            return null;
        }
    }
    try {
        $fresh = kiro_refresh_token($cred, $useProxy);
        if ($fresh === null) {
            return null;
        }
        if ($sourceKeyId > 0) {
            db()->prepare('UPDATE source_keys SET key_value = ? WHERE id = ?')
                ->execute([key_encrypt(kiro_serialize_credential($fresh)), $sourceKeyId]);
        }
        return $fresh;
    } finally {
        if ($r && $locked) {
            try { $r->del('kiro_refresh_lock:' . $sourceKeyId); } catch (\Throwable $e) {}
        }
    }
}

/** 取本次请求可用凭据（必要时先续期）；解析失败返回 null */
function kiro_resolve_credential(string $plainKey, int $sourceKeyId = 0, bool $useProxy = false): ?array
{
    $cred = kiro_parse_credential($plainKey);
    if ($cred === null) {
        return null;
    }
    if (!kiro_needs_refresh($cred) || (string)$cred['refreshToken'] === '') {
        return $cred;
    }
    return kiro_refresh_and_persist($cred, $sourceKeyId, $useProxy) ?? $cred;
}
