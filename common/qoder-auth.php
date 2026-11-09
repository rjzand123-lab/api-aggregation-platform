<?php
/**
 * Qoder 凭据结构：解析 / 序列化 / 过期判定（protocol=qoder 专用）
 *
 * 凭据存储在 source_keys.key_value（AES-256-GCM 密文），明文 JSON 形状：
 *   {"token":"jt-...","refreshToken":"jrt-...","uid":"...","machineId":"uuid",
 *    "expiresAtMs":1796...,"pat":"pt-..."(可选，refresh 失效后兜底)}
 *
 * 本文件只做纯函数，不联网、不写库（网络与续期见 common/qoder-token.php）。
 *
 * 关联：common/qoder-token.php、common/qoder-upstream.php、common/qoder-catalog.php
 */
declare(strict_types=1);

/** 提前续期阈值：token 24h 有效，提前 5 分钟换 */
const QODER_REFRESH_AHEAD_MS = 300000;

/** PAT 形状校验：pt- 前缀，仅字母数字下划线与连字符 */
function qoder_validate_pat(string $pat): bool
{
    return (bool)preg_match('/^pt-[A-Za-z0-9_-]{6,200}$/', $pat);
}

/** 解析明文凭据；裸 jt- token 也接受（但无法自动续期） */
function qoder_parse_credential(string $plain): ?array
{
    $plain = trim($plain);
    if ($plain === '' || strlen($plain) > 4096) {
        return null;
    }
    if ($plain[0] !== '{') {
        if (!preg_match('/^jt-[A-Za-z0-9_-]{6,200}$/', $plain)) {
            return null;
        }
        return ['token' => $plain, 'refreshToken' => '', 'uid' => '', 'machineId' => '', 'expiresAtMs' => 0, 'pat' => ''];
    }
    $j = json_decode($plain, true);
    if (!is_array($j)) {
        return null;
    }
    $token = trim((string)($j['token'] ?? $j['accessToken'] ?? ''));
    if ($token === '' || strlen($token) > 200) {
        return null;
    }
    return [
        'token'        => $token,
        'refreshToken' => trim((string)($j['refreshToken'] ?? '')),
        'uid'          => trim((string)($j['uid'] ?? '')),
        'machineId'    => trim((string)($j['machineId'] ?? '')),
        'expiresAtMs'  => (int)($j['expiresAtMs'] ?? 0),
        'pat'          => trim((string)($j['pat'] ?? '')),
    ];
}

/** 序列化凭据（写库 / 返回管理员） */
function qoder_serialize_credential(array $c): string
{
    $out = [
        'token'        => (string)$c['token'],
        'refreshToken' => (string)($c['refreshToken'] ?? ''),
        'uid'          => (string)($c['uid'] ?? ''),
        'machineId'    => (string)($c['machineId'] ?? ''),
        'expiresAtMs'  => (int)($c['expiresAtMs'] ?? 0),
    ];
    if ((string)($c['pat'] ?? '') !== '') {
        $out['pat'] = (string)$c['pat'];
    }
    return (string)json_encode($out, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
}

/** 解析上游 expires_at（ISO / 秒 / 毫秒）或 expires_in（秒 / 毫秒）为毫秒时间戳 */
function qoder_token_expiry(array $doc): int
{
    $at = $doc['expires_at'] ?? null;
    if (is_string($at)) {
        $ts = strtotime($at);
        if ($ts !== false) {
            return $ts * 1000;
        }
    }
    if (is_numeric($at)) {
        $n = (float)$at;
        return $n < 1e12 ? (int)($n * 1000) : (int)$n;
    }
    $in = $doc['expires_in'] ?? null;
    if (is_numeric($in) && (float)$in > 0) {
        $n = (float)$in;
        return (int)((time() + ($n < 1e6 ? $n : $n / 1000)) * 1000);
    }
    return 0;
}

/** 距过期不足阈值（或有效期未知）时判定需要续期 */
function qoder_needs_refresh(array $cred): bool
{
    $exp = (int)($cred['expiresAtMs'] ?? 0);
    if ($exp <= 0) {
        return false;
    }
    return $exp - (int)(microtime(true) * 1000) < QODER_REFRESH_AHEAD_MS;
}
