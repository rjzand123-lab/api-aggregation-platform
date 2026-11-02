<?php
/**
 * WorkBuddy token 刷新（protocol=workbuddy 专用）
 *
 * 职责单一：只负责「拿 refreshToken 换新 accessToken」并回写数据库。
 * 从 workbuddy-auth.php 拆出，因为刷新涉及网络 + 并发锁 + 写库，
 * 与「凭据解析/判断是否过期」的纯函数逻辑是两回事。
 *
 * 关联文件：
 *   - common/workbuddy-auth.php   凭据解析、序列化、是否为过期判断
 *   - common/crypt.php            key_encrypt
 *   - common/redis.php            并发刷新短锁
 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/redis.php';

/** 刷新接口超时（秒） */
const WORKBUDDY_REFRESH_TIMEOUT = 15;

/** 并发刷新锁的持有时间（秒） */
const WORKBUDDY_REFRESH_LOCK_TTL = 20;

/**
 * 刷新接口的请求头（含 refreshToken 与客户端身份块）。
 *
 * 从 workbuddy_refresh_token 拆出，让「拼头」与「发请求 + 解析」各自独立可读。
 *
 * @return array<string> 形如 "Header: value" 的字符串数组
 */
function workbuddy_refresh_headers(array $cred): array
{
    $domain = (string)$cred['domain'];
    $origin = workbuddy_origin($domain);
    $headers = [
        'Accept: application/json, text/plain, */*',
        'Content-Type: application/json',
        'X-Requested-With: XMLHttpRequest',
        'Origin: ' . $origin,
        'Referer: ' . $origin . '/',
        'X-Product: SaaS',
        'X-IDE-Type: WorkBuddy',
        'X-IDE-Name: WorkBuddy',
        'X-Private-Data: true',
        'x-codebuddy-request: 1',
        'X-Refresh-Token: ' . (string)$cred['refreshToken'],
        'X-Auth-Refresh-Source: plugin',
        'Authorization: Bearer ' . (string)$cred['accessToken'],
    ];
    if ((string)$cred['uid'] !== '') {
        $headers[] = 'X-User-Id: ' . $cred['uid'];
    }
    if ($domain !== '') {
        $headers[] = 'X-Domain: ' . $domain;
    }
    return $headers;
}

/**
 * 调用上游刷新接口换新 token。
 *
 * @return array{accessToken:string,refreshToken:string,expiresAtMs:int,domain:string}|null
 *         失败返回 null（调用方按原 token 继续）
 */
function workbuddy_refresh_token(array $cred): ?array
{
    $refreshToken = (string)$cred['refreshToken'];
    if ($refreshToken === '') {
        return null;
    }
    $domain = (string)$cred['domain'];
    $base   = workbuddy_chat_base($domain);

    $ch = curl_init($base . '/v2/plugin/auth/token/refresh');
    curl_setopt_array($ch, [
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => '',
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => WORKBUDDY_REFRESH_TIMEOUT,
        CURLOPT_CONNECTTIMEOUT => 5,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => workbuddy_refresh_headers($cred),
    ]);
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    if (!is_string($raw) || $http < 200 || $http >= 300) {
        return null;
    }
    $j = json_decode($raw, true);
    if (!is_array($j) || (int)($j['code'] ?? -1) !== 0) {
        return null;
    }
    $data = is_array($j['data'] ?? null) ? $j['data'] : [];
    $newAccess = (string)($data['accessToken'] ?? '');
    if ($newAccess === '') {
        return null;
    }
    $expiresIn = (int)($data['expiresIn'] ?? 0);
    return [
        'accessToken'  => $newAccess,
        'refreshToken' => (string)($data['refreshToken'] ?? $refreshToken),
        'expiresAtMs'  => $expiresIn > 0 ? (int)((time() + $expiresIn) * 1000) : 0,
        'domain'       => (string)($data['domain'] ?? $domain),
    ];
}

/**
 * 刷新并把新凭据回写到 source_keys。
 *
 * 并发保护：Redis 短锁，抢不到锁的进程直接返回 null（用原 token 继续，
 * 大概率另一个进程已经刷好了，下次请求自然读到新值）。
 *
 * @param int $sourceKeyId source_keys.id；0 表示老库回退（api_sources.api_key），不回写
 */
function workbuddy_refresh_and_persist(array $cred, int $sourceKeyId): ?array
{
    if ($sourceKeyId <= 0) {
        return workbuddy_refresh_token($cred);
    }
    $lockKey = 'wb_refresh_lock:' . $sourceKeyId;
    $r = redis();
    $locked = false;
    if ($r) {
        try {
            $locked = (bool)$r->set($lockKey, '1', ['nx', 'ex' => WORKBUDDY_REFRESH_LOCK_TTL]);
        } catch (\Throwable $e) {
            $locked = false;
        }
        if (!$locked) {
            return null; // 别的进程正在刷，本次用原 token
        }
    }
    try {
        $fresh = workbuddy_refresh_token($cred);
        if ($fresh === null) {
            return null;
        }
        $merged = [
            'accessToken'  => $fresh['accessToken'],
            'refreshToken' => $fresh['refreshToken'],
            'uid'          => (string)$cred['uid'],
            'domain'       => $fresh['domain'] !== '' ? $fresh['domain'] : (string)$cred['domain'],
            'expiresAtMs'  => $fresh['expiresAtMs'],
        ];
        db()->prepare('UPDATE source_keys SET key_value = ? WHERE id = ?')
            ->execute([key_encrypt(workbuddy_serialize_credential($merged)), $sourceKeyId]);
        return $merged;
    } finally {
        if ($r && $locked) {
            try { $r->del($lockKey); } catch (\Throwable $e) {}
        }
    }
}
