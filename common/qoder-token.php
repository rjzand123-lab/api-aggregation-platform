<?php
/**
 * Qoder jobToken 生命周期（protocol=qoder 专用）
 *
 * 职责：
 *   1. PAT（pt-）→ jobToken 交换，并补 uid（userinfo 用普通 Bearer，无需 COSY）
 *   2. jobToken 过期前用 refresh_token 续期（refresh_token 会轮换，必须回写）
 *   3. 续期失败回落 PAT 重换；结果回写 source_keys.key_value
 *
 * 上游接口（实测 2026-11-09）：
 *   POST /api/v1/jobToken/exchange   {"personal_token":"pt-..."}
 *   POST /api/v1/jobToken/refresh    {"refresh_token":"jrt-..."}
 *   GET  /api/v1/userinfo            Authorization: Bearer <jt/jrt>
 *
 * 关联：common/qoder-auth.php（纯函数）、common/crypt.php、common/redis.php
 * 安全：token/PAT 只在内存与数据库密文中流转，不写日志。 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/redis.php';
require_once __DIR__ . '/qoder-auth.php';
require_once __DIR__ . '/qoder-sign.php';

/** 续期并发锁 TTL（秒） */
const QODER_REFRESH_LOCK_TTL = 20;

/** 发一次 JSON 请求，返回 {http,body,err}，不抛异常。@param array<string> $headers */
function qoder_http(string $url, array $headers, ?string $body = null, string $method = 'GET', int $timeout = 20): array
{
    $ch = curl_init($url);
    $opt = [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 6,
        CURLOPT_TIMEOUT        => $timeout,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => $headers,
    ];
    if ($method === 'POST') {
        $opt[CURLOPT_POST] = true;
        $opt[CURLOPT_POSTFIELDS] = (string)$body;
    }
    curl_setopt_array($ch, $opt);
    $raw = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err = curl_error($ch);
    return ['http' => $http, 'body' => is_string($raw) ? $raw : '', 'err' => $err];
}

/** OpenAPI 平面公共头（PAT 交换 / 刷新） */
function qoder_openapi_headers(): array
{
    return [
        'Content-Type: application/json',
        'Accept: application/json',
        'User-Agent: qoder-connect',
        'Cosy-Version: ' . QODER_OPENAPI_VERSION,
        'Cosy-ClientType: ' . QODER_OPENAPI_CLIENT_TYPE,
    ];
}

/** userinfo：普通 Bearer 即可。COSY 签名需要 uid，而这一步就是为了拿 uid */
function qoder_fetch_uid(string $token): string
{
    $r = qoder_http(QODER_OPENAPI . '/api/v1/userinfo', [
        'Authorization: Bearer ' . $token,
        'Accept: application/json',
        'User-Agent: qoder-connect',
    ]);
    if ($r['err'] !== '' || $r['http'] < 200 || $r['http'] >= 300) {
        return '';
    }
    $j = json_decode($r['body'], true);
    return is_array($j) ? trim((string)($j['id'] ?? '')) : '';
}

/** PAT → jobToken 交换，并补齐 uid / machineId。@return array{ok:bool,error:string,credential:array|null} */
function qoder_exchange_pat(string $pat): array
{
    $pat = trim($pat);
    if (!qoder_validate_pat($pat)) {
        return ['ok' => false, 'error' => 'PAT 格式不正确：应为 pt- 开头的令牌', 'credential' => null];
    }
    $r = qoder_http(
        QODER_OPENAPI . '/api/v1/jobToken/exchange',
        qoder_openapi_headers(),
        (string)json_encode(['personal_token' => $pat]),
        'POST'
    );
    if ($r['err'] !== '') {
        return ['ok' => false, 'error' => '连不上 Qoder OpenAPI，请检查服务器网络', 'credential' => null];
    }
    if ($r['http'] === 401 || $r['http'] === 403) {
        return ['ok' => false, 'error' => 'PAT 被拒绝（可能已吊销或填错）', 'credential' => null];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        return ['ok' => false, 'error' => 'PAT 交换失败（上游 HTTP ' . $r['http'] . '）', 'credential' => null];
    }
    $j = json_decode($r['body'], true);
    $token = is_array($j) ? trim((string)($j['token'] ?? '')) : '';
    if ($token === '') {
        return ['ok' => false, 'error' => 'PAT 交换没有返回 token（PAT 可能无效）', 'credential' => null];
    }
    $uid = qoder_fetch_uid($token);
    if ($uid === '') {
        return ['ok' => false, 'error' => '无法读取 Qoder 账号信息（uid），PAT 可能已失效', 'credential' => null];
    }
    return ['ok' => true, 'error' => '', 'credential' => [
        'token'        => $token,
        'refreshToken' => trim((string)($j['refresh_token'] ?? '')),
        'uid'          => $uid,
        'machineId'    => qoder_uuid4(),
        'expiresAtMs'  => qoder_token_expiry($j),
        'pat'          => $pat,
    ]];
}

/** 用 refresh_token 换新 token；失败返回 null */
function qoder_refresh_token(array $cred): ?array
{
    $rt = trim((string)($cred['refreshToken'] ?? ''));
    if ($rt === '') {
        return null;
    }
    $r = qoder_http(
        QODER_OPENAPI . '/api/v1/jobToken/refresh',
        qoder_openapi_headers(),
        (string)json_encode(['refresh_token' => $rt]),
        'POST'
    );
    if ($r['err'] !== '' || $r['http'] < 200 || $r['http'] >= 300) {
        return null;
    }
    $j = json_decode($r['body'], true);
    $token = is_array($j) ? trim((string)($j['token'] ?? '')) : '';
    if ($token === '') {
        return null;
    }
    return [
        'token'        => $token,
        'refreshToken' => trim((string)($j['refreshToken'] ?? $j['refresh_token'] ?? '')),
        'uid'          => (string)($cred['uid'] ?? ''),
        'machineId'    => (string)($cred['machineId'] ?? ''),
        'expiresAtMs'  => qoder_token_expiry($j),
        'pat'          => (string)($cred['pat'] ?? ''),
    ];
}

/** 续期并回写（Redis 短锁防并发轮换失效） */
function qoder_refresh_and_persist(array $cred, int $sourceKeyId): ?array
{
    $r = $sourceKeyId > 0 ? redis() : null;
    $locked = false;
    if ($r) {
        try {
            $locked = (bool)$r->set('qoder_refresh_lock:' . $sourceKeyId, '1', ['nx', 'ex' => QODER_REFRESH_LOCK_TTL]);
        } catch (\Throwable $e) {
            $locked = false;
        }
        if (!$locked) {
            return null; // 其它进程正在续期，本次用原 token
        }
    }
    try {
        $fresh = qoder_refresh_token($cred);
        if ($fresh === null && (string)($cred['pat'] ?? '') !== '') {
            $ex = qoder_exchange_pat((string)$cred['pat']);
            $fresh = $ex['ok'] ? $ex['credential'] : null;
        }
        if ($fresh === null) {
            return null;
        }
        if ((int)($fresh['expiresAtMs'] ?? 0) <= 0) {
            $fresh['expiresAtMs'] = (int)(microtime(true) * 1000) + 3600000;
        }
        if ($sourceKeyId > 0) {
            db()->prepare('UPDATE source_keys SET key_value = ? WHERE id = ?')
                ->execute([key_encrypt(qoder_serialize_credential($fresh)), $sourceKeyId]);
        }
        return $fresh;
    } finally {
        if ($r && $locked) {
            try { $r->del('qoder_refresh_lock:' . $sourceKeyId); } catch (\Throwable $e) {}
        }
    }
}

/** 取本次请求可用凭据（必要时先续期）；解析失败返回 null */
function qoder_resolve_credential(string $plainKey, int $sourceKeyId = 0): ?array
{
    $cred = qoder_parse_credential($plainKey);
    if ($cred === null) {
        return null;
    }
    if (!qoder_needs_refresh($cred)) {
        return $cred;
    }
    return qoder_refresh_and_persist($cred, $sourceKeyId) ?? $cred;
}
