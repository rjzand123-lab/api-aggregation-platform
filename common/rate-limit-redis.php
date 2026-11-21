<?php
/**
 * 客户端限速（Redis）：分钟窗口计数 + 并发槽位
 *
 * 职责：只提供两个原子限速维度，供 v1 网关入口按需调用，不做业务判断、不读数据库。
 *   1. 分钟窗口计数 rl_window_allow()：每密钥/每 IP 的「每分钟请求数」；
 *      键 rl:w:{bucket}:{YmdHi}，INCR 计数，首次写入设 70s TTL（跨分钟自然过期）。
 *   2. 并发槽位 rl_conc_acquire()/rl_conc_release()：每密钥「同时在跑的请求数」；
 *      键 rl:c:{keyId}（ZSET，score=槽位到期时间戳，member=一次性 token），
 *      申请时先按 score 清理过期槽位实现自愈，TTL=2*槽位TTL 兜底防键泄漏。
 *
 * 前缀：键前缀已由 common/redis.php 的 Redis::OPT_PREFIX 统一加好，本文件只用短 key。
 *
 * 可用性契约（fail-open，硬性要求）：
 *   redis() 返回 null（未装扩展/连接失败）或任意 Redis 异常时一律「放行」并返回
 *   degraded=true，绝不因限速组件故障阻断网关流量；degraded 供上层打日志/告警。
 *
 * 调用方注意：$bucket 由调用方保证不含用户原文（如固定前缀 "acct:123"）；
 * 本文件仍做兜底校验（空串 / 超 200 字符直接放行 + degraded）。
 */
declare(strict_types=1);

require_once __DIR__ . '/redis.php';

/** 窗口 key 的 bucket 兜底校验：拒绝空串与超长，避免污染键空间 */
function rl_bucket_valid(string $bucket): bool
{
    return $bucket !== '' && strlen($bucket) <= 200;
}

/**
 * 取 Redis 连接；不可用（返回 null）或 redis() 自身抛异常时统一返回 null。
 * 必须由本函数兜住异常：redis() 在 try 之外直接调用会让异常冒到网关。
 */
function rl_conn(): ?Redis
{
    try {
        return redis();
    } catch (Throwable $e) {
        return null;
    }
}

/**
 * 分钟窗口计数：同一 bucket 在同一分钟内累加，超限拒绝。
 * @param string $bucket 计数桶，如 "acct:123" / "ip:1.2.3.4"
 * @param int $limit 上限；<=0 表示不限（直接放行，不写 Redis）
 * @return array{allowed:bool,count:int,remaining:int,retry_after:int,degraded:bool}
 *   retry_after = 距离下一分钟窗口的秒数（超限时给客户端 Retry-After 用）
 */
function rl_window_allow(string $bucket, int $limit): array
{
    // 不限流：不触碰 Redis，避免无意义写放大
    if ($limit <= 0) {
        return ['allowed' => true, 'count' => 0, 'remaining' => 0, 'retry_after' => 0, 'degraded' => false];
    }

    $r = rl_conn();
    if (!$r || !rl_bucket_valid($bucket)) {
        // Redis 不可用 / 桶名非法：放行并标记降级
        return ['allowed' => true, 'count' => 0, 'remaining' => 0, 'retry_after' => 0, 'degraded' => true];
    }

    $now = time();
    $key = 'rl:w:' . $bucket . ':' . date('YmdHi', $now);
    try {
        $count = (int)$r->incr($key);
        if ($count === 1) {
            $r->expire($key, 70); // 窗口 60s + 10s 冗余，避免边界秒丢计数
        }
        if ($count > $limit) {
            return [
                'allowed' => false,
                'count' => $count,
                'remaining' => 0,
                'retry_after' => 60 - (int)date('s', $now),
                'degraded' => false,
            ];
        }
        return [
            'allowed' => true,
            'count' => $count,
            'remaining' => max(0, $limit - $count),
            'retry_after' => 0,
            'degraded' => false,
        ];
    } catch (Throwable $e) {
        return ['allowed' => true, 'count' => 0, 'remaining' => 0, 'retry_after' => 0, 'degraded' => true];
    }
}

/**
 * 并发槽位申请。
 * @param int $keyId 客户端密钥 id
 * @param int $limit 并发上限；<=0 表示不限（放行且不占槽）
 * @param int $ttl 槽位自愈 TTL 秒（默认 180），防止进程被杀后槽位永久占用
 * @return array{allowed:bool,current:int,token:string,degraded:bool}
 *   token 用于释放；被拒绝时 token 为空串
 */
function rl_conc_acquire(int $keyId, int $limit, int $ttl = 180): array
{
    // 不限并发：放行且不占槽
    if ($limit <= 0) {
        return ['allowed' => true, 'current' => 0, 'token' => '', 'degraded' => false];
    }

    $r = rl_conn();
    if (!$r || $keyId <= 0) {
        // Redis 不可用 / keyId 非法（调用方 bug）：放行并标记降级
        return ['allowed' => true, 'current' => 0, 'token' => '', 'degraded' => true];
    }
    if ($ttl < 1) {
        $ttl = 1;
    }

    $key = 'rl:c:' . $keyId;
    $now = time();
    try {
        // 自愈：先清掉已到期（score <= now）的槽位，防止异常退出残留永久占位
        $r->zRemRangeByScore($key, '-inf', (string)$now);
        $current = (int)$r->zCard($key);
        if ($current >= $limit) {
            return ['allowed' => false, 'current' => $current, 'token' => '', 'degraded' => false];
        }
        $token = bin2hex(random_bytes(8));
        $r->zAdd($key, $now + $ttl, $token);
    } catch (Throwable $e) {
        return ['allowed' => true, 'current' => 0, 'token' => '', 'degraded' => true];
    }

    // 键级 TTL 兜底单独 catch：即便设置失败也不能丢掉已拿到的 token
    try {
        $r->expire($key, $ttl * 2);
    } catch (Throwable $e) {
        // 忽略：槽位自身 score 到期仍会被下次清理
    }
    return ['allowed' => true, 'current' => $current + 1, 'token' => $token, 'degraded' => false];
}

/** 释放并发槽位（幂等；token 空则什么都不做） */
function rl_conc_release(int $keyId, string $token): void
{
    if ($keyId <= 0 || $token === '' || strlen($token) > 64) {
        return;
    }
    $r = rl_conn();
    if (!$r) {
        return;
    }
    try {
        $r->zRem('rl:c:' . $keyId, $token);
    } catch (Throwable $e) {
        // 释放失败无害：槽位靠 score 到期自愈
    }
}
