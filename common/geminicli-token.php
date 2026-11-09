<?php
/**
 * Gemini CLI 凭据续期与回写（protocol=gemini-cli 专用）
 *
 * 刷新请求照抄 google-auth-library 的行为（参考实现直接用它，本网关手写同一请求）：
 *   POST https://oauth2.googleapis.com/token
 *   form: client_id + client_secret + refresh_token + grant_type=refresh_token
 * 成功返回 {access_token, expires_in, scope, token_type}；Google 也可能轮换
 * refresh_token，故响应里带新值时以新值为准。
 *
 * 并发风险：同一凭据被多个请求同时续期会把旧 refresh_token 用废，因此回写前
 * 抢 Redis 短锁（与 kiro-token.php 同一套路），抢不到就沿用旧 token。
 *
 * 关联：common/geminicli-auth.php（纯函数）、common/crypt.php、common/redis.php、
 *       common/geminicli-project.php、common/proxy-upstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/redis.php';
require_once __DIR__ . '/geminicli-auth.php';

/**
 * 通用 JSON/表单请求（不抛异常）。
 * @param array<int,string> $headers
 * @return array{http:int,body:string,err:string}
 */
function geminicli_http(string $url, array $headers, ?string $body, string $method = 'POST', bool $useProxy = false, int $timeout = 25): array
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
    if ($useProxy && function_exists('curl_apply_proxy')) {
        curl_apply_proxy($ch, ['use_proxy' => 1]);
    }
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);
    return ['http' => $http, 'body' => is_string($raw) ? $raw : '', 'err' => $err];
}

/** token 响应 → 凭据（保留旧 refresh_token / project_id；Google 也可能轮换 refresh） */
function geminicli_credential_from_token(array $doc, array $old): array
{
    $in = $doc['expires_in'] ?? 0;
    $expMs = is_numeric($in) && (float)$in > 0
        ? (int)((time() + (float)$in) * 1000)
        : (int)(microtime(true) * 1000) + 3600000;
    return [
        'accessToken'  => trim((string)($doc['access_token'] ?? '')),
        'refreshToken' => trim((string)($doc['refresh_token'] ?? ($old['refreshToken'] ?? ''))),
        'expiresAtMs'  => $expMs,
        'scope'        => trim((string)($doc['scope'] ?? ($old['scope'] ?? GEMINI_OAUTH_SCOPE))),
        'tokenType'    => trim((string)($doc['token_type'] ?? 'Bearer')),
        'projectId'    => trim((string)($old['projectId'] ?? '')),
    ];
}

/**
 * 用 refresh_token 换新 token。
 * @return array{ok:bool,credential:array|null,http:int,error:string,body:string}
 */
function geminicli_refresh_token(array $cred, bool $useProxy = false): array
{
    $rt = trim((string)($cred['refreshToken'] ?? ''));
    if ($rt === '') {
        return ['ok' => false, 'credential' => null, 'http' => 0, 'error' => '凭据里没有 refresh_token，无法自动续期（请重新粘贴 oauth_creds.json）', 'body' => ''];
    }
    $form = http_build_query([
        'client_id'     => GEMINI_OAUTH_CLIENT_ID,
        'client_secret' => geminicli_oauth_client_secret(),
        'refresh_token' => $rt,
        'grant_type'    => 'refresh_token',
    ]);
    $r = geminicli_http(GEMINI_OAUTH_TOKEN_URL, [
        'Content-Type: application/x-www-form-urlencoded',
        'Accept: application/json',
    ], $form, 'POST', $useProxy);
    if ($r['err'] !== '') {
        return ['ok' => false, 'credential' => null, 'http' => 0, 'error' => '网络错误：' . $r['err'], 'body' => ''];
    }
    $j = json_decode($r['body'], true);
    $at = is_array($j) ? trim((string)($j['access_token'] ?? '')) : '';
    if ($r['http'] < 200 || $r['http'] >= 300 || $at === '') {
        // 上游错误体可能回显 refresh_token 片段，一律先脱敏再外传
        $secrets = [$rt, (string)($cred['accessToken'] ?? '')];
        $rawMsg = is_array($j) ? (string)($j['error_description'] ?? $j['error'] ?? '') : '';
        $reason = $rawMsg !== '' ? geminicli_mask($rawMsg, $secrets) : '上游未返回说明';
        return [
            'ok'         => false,
            'credential' => null,
            'http'       => $r['http'],
            'error'      => 'Google 拒绝刷新（HTTP ' . $r['http'] . '）：' . $reason,
            'body'       => geminicli_mask($r['body'], $secrets),
        ];
    }
    return ['ok' => true, 'credential' => geminicli_credential_from_token($j, $cred), 'http' => $r['http'], 'error' => '', 'body' => ''];
}

/** 把凭据密文回写 source_keys（keyId=0 时只返回，不落库） */
function geminicli_persist_credential(array $cred, int $keyId): void
{
    if ($keyId <= 0) {
        return;
    }
    db()->prepare('UPDATE source_keys SET key_value = ? WHERE id = ?')
        ->execute([key_encrypt(geminicli_serialize_credential($cred)), $keyId]);
}

/** 续期并回写（抢不到锁返回 null，本次沿用旧 token，上游 401 会暴露） */
function geminicli_refresh_and_persist(array $cred, int $keyId, bool $useProxy = false): ?array
{
    $r = $keyId > 0 ? redis() : null;
    $locked = false;
    if ($r) {
        try {
            $locked = (bool)$r->set('geminicli_refresh_lock:' . $keyId, '1', ['nx', 'ex' => GEMINI_REFRESH_LOCK_TTL]);
        } catch (\Throwable $e) {
            $locked = false;
        }
        if (!$locked) {
            return null;
        }
    }
    try {
        $res = geminicli_refresh_token($cred, $useProxy);
        if (!$res['ok'] || $res['credential'] === null) {
            return null;
        }
        geminicli_persist_credential($res['credential'], $keyId);
        return $res['credential'];
    } finally {
        if ($r && $locked) {
            try { $r->del('geminicli_refresh_lock:' . $keyId); } catch (\Throwable $e) {}
        }
    }
}

/** 取本次请求可用凭据（必要时先续期）；解析失败返回 null */
function geminicli_resolve_credential(string $plainKey, int $sourceKeyId = 0, bool $useProxy = false): ?array
{
    $cred = geminicli_parse_credential($plainKey);
    if ($cred === null) {
        return null;
    }
    if (!geminicli_needs_refresh($cred) || (string)$cred['refreshToken'] === '') {
        return $cred;
    }
    return geminicli_refresh_and_persist($cred, $sourceKeyId, $useProxy) ?? $cred;
}
